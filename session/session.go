package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/fusion"
	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
)

// contextBars is how many candles from before the start the chart shows.
const contextBars = 100

// maxClockSkew is the largest difference to the server clock live trading
// accepts. Finding a lost order relies on timestamps.
const maxClockSkew = 5 * time.Second

// Session compares strategies on live candles. Its state is saved after every
// change, so it continues where it stopped when started again.
type Session struct {
	cfg     Config
	api     API
	live    *live
	reports engine.Reports
	path    string
	log     *slog.Logger
	clock   func() time.Time

	meta    market.Meta
	fee     decimal.Decimal
	step    time.Duration
	inst    []engine.Instance
	history []market.Candle // closed candles, warmup first
	forming *market.Candle  // the candle in progress
	waiting time.Time       // since when candles are missing
	st      state
}

type state struct {
	Pair       string          `json:"pair"`
	Interval   string          `json:"interval"`
	CreatedAt  time.Time       `json:"createdAt"`
	Lead       []market.Candle `json:"lead"`
	Bars       []market.Candle `json:"bars"` // closed since the start
	Strategies []*member       `json:"strategies"`
}

type member struct {
	Label    string          `json:"label"`
	Strategy string          `json:"strategy"`
	Params   map[string]any  `json:"params"`
	Mode     string          `json:"mode"`
	Cash     float64         `json:"cash"`
	Account  *engine.Account `json:"account"`
	Equity   []float64       `json:"equity"`
	Held     int             `json:"held"`
	Halted   bool            `json:"halted"`
	Stopping bool            `json:"stopping,omitempty"` // maximum loss reached, selling
	Status   string          `json:"status"`
	Pending  *Pending        `json:"pending,omitempty"`
}

// New prepares a session. trader may be nil unless a strategy is live.
func New(cfg Config, api API, trader Trader, stateDir string, reports engine.Reports, log *slog.Logger) (*Session, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Session{cfg: cfg, api: api, reports: reports, log: log, clock: time.Now, path: statePath(stateDir, cfg.Name)}
	s.step, _ = market.Duration(cfg.Interval)
	var err error
	if s.inst, err = engine.BuildAll(cfg.specs()); err != nil {
		return nil, err
	}
	if cfg.HasLive() {
		if trader == nil {
			return nil, errors.New("a live strategy needs a trading key")
		}
		s.live = &live{api: api, trader: trader, limits: cfg.Live, step: time.Second, wait: time.Minute}
	}
	return s, nil
}

// ReportID is the report this session writes to.
func (s *Session) ReportID() string { return ReportID(s.cfg.Name) }

func statePath(dir, name string) string { return filepath.Join(dir, engine.Slug(name)+".json") }

// LockPath is the file that exists while the named session runs. It is left
// behind if the session is killed.
func LockPath(stateDir, name string) string { return statePath(stateDir, name) + ".lock" }

// Run runs until ctx is cancelled.
func (s *Session) Run(ctx context.Context) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.start(ctx); err != nil {
		return err
	}
	defer func() {
		if err := s.publish(false); err != nil {
			s.log.Error("cannot write the report", "err", err)
		}
	}()
	s.log.Info("session started", "pair", s.cfg.Pair, "interval", s.cfg.Interval, "strategies", len(s.inst), "fee", s.fee)
	for {
		if err := s.tick(ctx, s.clock()); err != nil {
			if errors.Is(err, errState) {
				return err
			}
			if ctx.Err() == nil {
				s.log.Warn("update failed, trying again", "err", err)
			}
		}
		if err := s.publish(true); err != nil {
			s.log.Error("cannot write the report", "err", err)
		}
		if sleep(ctx, s.cfg.Poll) != nil {
			s.log.Info("session stopped, start it again to continue")
			return nil
		}
	}
}

// lock keeps two processes from running the same session.
func (s *Session) lock() (func(), error) {
	p := LockPath(filepath.Dir(s.path), s.cfg.Name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("session %q seems to be running already. If it is not, delete %s", s.cfg.Name, p)
	}
	if err != nil {
		return nil, err
	}
	fmt.Fprintln(f, os.Getpid())
	f.Close()
	return func() { os.Remove(p) }, nil
}

func (s *Session) start(ctx context.Context) error {
	p, err := s.api.Pair(ctx, s.cfg.Pair)
	if err != nil {
		return err
	}
	s.meta = market.Meta{Pair: p}
	acc, err := s.api.Account(ctx)
	if err != nil {
		return fmt.Errorf("cannot read the fee tier: %w", err)
	}
	s.fee = acc.CurrentTier.Fee

	fresh, err := s.load()
	if err != nil {
		return err
	}
	now, warmup := s.clock(), contextBars
	for _, i := range s.inst {
		warmup = max(warmup, i.Impl.Warmup())
	}
	since := now.Add(-time.Duration(warmup+20) * s.step) // a few more, in case some are missing
	if last := time.Unix(s.lastBar(), 0); !fresh && last.Before(since) {
		since = last // leave no hole after a long break
	}
	if from, ok := s.hole(now); !fresh && ok && time.Unix(from, 0).Before(since) {
		since = time.Unix(from, 0)
	}
	cs, err := s.closed(ctx, since, now)
	if err != nil {
		return err
	}
	if len(cs) < warmup {
		return fmt.Errorf("only %d closed candles are available, the strategies need %d", len(cs), warmup)
	}
	s.history = cs
	if fresh {
		s.st.Lead = slices.Clone(cs[len(cs)-contextBars:])
	} else {
		s.fill(cs)
		s.catchUp(cs)
	}
	if s.live != nil {
		s.live.pair = p
		if err := s.checkLive(ctx, fresh); err != nil {
			return fmt.Errorf("live trading check failed: %w", err)
		}
	}
	return s.save()
}

// closed downloads the candles that have closed by now.
func (s *Session) closed(ctx context.Context, since, now time.Time) ([]market.Candle, error) {
	cs, err := market.FetchBack(ctx, s.api, s.cfg.Pair, s.cfg.Interval, since, now, nil)
	for len(cs) > 0 && time.Unix(cs[len(cs)-1].Time, 0).Add(s.step).After(now) {
		cs = cs[:len(cs)-1]
	}
	return cs, err
}

// catchUp books candles missed while the session was not running. Strategies
// don't trade on them: that moment has passed.
func (s *Session) catchUp(cs []market.Candle) {
	last := s.lastBar()
	for _, c := range cs {
		if c.Time > last {
			s.record(c)
		}
	}
}

func (s *Session) lastBar() int64 {
	if n := len(s.st.Bars); n > 0 {
		return s.st.Bars[n-1].Time
	}
	if len(s.st.Lead) == 0 {
		return 0
	}
	return s.st.Lead[len(s.st.Lead)-1].Time
}

// record values every strategy at the close of a candle.
func (s *Session) record(c market.Candle) {
	s.st.Bars = append(s.st.Bars, c)
	for _, m := range s.st.Strategies {
		m.Equity = append(m.Equity, m.Account.Equity(c.Close))
		if m.Account.Quantity.IsPositive() {
			m.Held++
		}
	}
}

func (s *Session) checkLive(ctx context.Context, fresh bool) error {
	before := time.Now()
	server, err := s.api.ServerTime(ctx)
	if err != nil {
		return err
	}
	mid := before.Add(time.Since(before) / 2)
	if skew := server.Sub(mid).Abs(); skew > maxClockSkew {
		return fmt.Errorf("this computer's clock differs from the server's by %s", skew.Round(time.Second))
	}
	m := s.liveMember()
	if m.Pending != nil {
		s.log.Info("settling an order from the last run", "side", m.Pending.Order.Side, "sent", m.Pending.SentAt)
		known := map[string]bool{}
		for _, t := range m.Account.Trades {
			known[t.OrderID] = true
		}
		f, ok, err := s.live.recover(ctx, *m.Pending, known)
		if err != nil {
			return fmt.Errorf("an order from the last run is not settled: %w", err)
		}
		if ok {
			m.Account.Apply(m.Pending.Order, f)
		}
		m.Pending = nil
		if m.Status == statusUnknown {
			m.Halted, m.Status = false, ""
		}
		if err := s.save(); err != nil {
			return err
		}
	}
	open, err := s.live.trader.Orders(ctx, fusion.ListFilter{Pair: s.cfg.Pair, Status: "open"})
	if err != nil {
		return err
	}
	if n := len(open.Data); n > 0 {
		return fmt.Errorf("there are %d open orders for %s, cancel them first", n, s.cfg.Pair)
	}
	bal, err := s.live.trader.Balances(ctx)
	if err != nil {
		return err
	}
	have := map[string]decimal.Decimal{}
	for _, b := range bal {
		have[b.Symbol] = b.Available
	}
	quote, base := s.meta.QuoteAsset, s.meta.BaseAsset
	if have[quote].LessThan(m.Account.Cash) {
		return fmt.Errorf("the strategy expects %s %s to be available, the account has %s", m.Account.Cash.StringFixed(2), quote, have[quote].StringFixed(2))
	}
	if have[base].LessThan(m.Account.Quantity) {
		return fmt.Errorf("the strategy holds %s %s, the account has only %s", m.Account.Quantity, base, have[base])
	}
	return nil
}

func (s *Session) liveMember() *member {
	for _, m := range s.st.Strategies {
		if m.Mode == engine.ModeLive {
			return m
		}
	}
	return nil
}

// tick fetches candles and lets the strategies act on a newly closed one.
func (s *Session) tick(ctx context.Context, now time.Time) error {
	last := s.lastBar()
	missing := int(now.Sub(time.Unix(last, 0))/s.step) + 1
	var fresh []market.Candle
	var err error
	if missing > fusion.MaxCandles {
		fresh, err = s.closed(ctx, time.Unix(last+1, 0), now)
	} else {
		fresh, err = s.api.Candles(ctx, s.cfg.Pair, s.cfg.Interval, time.Time{}, max(3, missing))
	}
	if err != nil {
		return err
	}
	slices.SortFunc(fresh, func(a, b market.Candle) int { return int(a.Time - b.Time) })
	s.forming = nil
	var closed []market.Candle
	complete, next := true, last+int64(s.step/time.Second)
	for _, c := range fresh {
		if c.Time <= last {
			continue
		}
		if time.Unix(c.Time, 0).Add(s.step).After(now) {
			s.forming = &c
			break
		}
		complete = complete && c.Time == next
		next = c.Time + int64(s.step/time.Second)
		closed = append(closed, c)
	}
	if complete {
		s.waiting = time.Time{}
	} else {
		if s.waiting.IsZero() {
			s.waiting = now
			s.log.Warn("candles are missing, waiting for them", "after", time.Unix(last, 0).UTC())
		}
		if now.Sub(s.waiting) < holeWait {
			return nil
		}
		s.log.Warn("going on without the missing candles, they are filled in if they arrive")
		s.waiting = time.Time{}
	}
	added := 0
	for _, c := range closed {
		s.history = append(s.history, c)
		s.record(c)
		last = c.Time
		added++
	}
	if added == 0 {
		return nil
	}
	s.repair(ctx, now)
	if err := s.save(); err != nil {
		return err
	}
	// Act only while the close is recent, for example not after the computer slept.
	if age := now.Sub(time.Unix(last, 0).Add(s.step)); age > min(s.step, 5*time.Minute) {
		s.log.Warn("the last candle closed too long ago to trade on", "age", age.Round(time.Second))
		return nil
	}
	for i, m := range s.st.Strategies {
		if err := s.act(ctx, s.inst[i], m); err != nil {
			return err
		}
	}
	return nil
}

const statusUnknown = "stopped: the outcome of an order is unknown. Check your orders in Fusion, then restart the session to settle it"

func (s *Session) act(ctx context.Context, inst engine.Instance, m *member) error {
	if m.Halted {
		return nil
	}
	price := s.history[len(s.history)-1].Close
	if m.Mode == engine.ModeLive && m.Account.Equity(price) < m.Cash*(1-s.cfg.Live.MaxLoss) {
		m.Stopping = true
	}
	if !m.Stopping {
		o := m.Account.Decide(inst.Impl, s.history, s.meta, s.fee)
		if o == nil {
			return nil
		}
		return s.execute(ctx, m, *o, price)
	}
	// Sell everything, trying again each candle until it is done.
	sell := func() *engine.Order {
		return m.Account.Size(strategy.Signal{Kind: strategy.Target, Reason: "maximum loss reached"}, price, s.meta, s.fee)
	}
	if o := sell(); o != nil {
		if err := s.execute(ctx, m, *o, price); err != nil || m.Halted {
			return err
		}
	}
	if sell() == nil {
		m.Halted, m.Status = true, "stopped: maximum loss reached"
		s.log.Error("maximum loss reached, the strategy is stopped", "strategy", m.Label)
	}
	return s.save()
}

// execute carries out an order on paper or for real and books the result. An
// error is returned only if the state can't be saved. Other failures are logged
// and shown in the strategy's status.
func (s *Session) execute(ctx context.Context, m *member, o engine.Order, last float64) error {
	log := s.log.With("strategy", m.Label, "mode", m.Mode, "side", o.Side, "reason", o.Reason)
	var f engine.Fill
	var err error
	if m.Mode == engine.ModeLive {
		if limit := decimal.NewFromFloat(s.cfg.Live.MaxOrder); o.Side == fusion.Buy && o.Amount.GreaterThan(limit) {
			o.Amount = limit.Div(s.meta.AmountIncrement).Floor().Mul(s.meta.AmountIncrement)
			if o.Amount.LessThan(s.meta.MinOrderAmount) {
				m.Status = "live.max_order is below the pair's minimum order"
				return s.save()
			}
		}
		m.Pending = &Pending{Order: o}
		// Once started, finish the order even if the session is being stopped.
		octx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Minute)
		f, err = s.live.execute(octx, m.Pending, last, s.save)
		cancel()
		if errors.Is(err, errUnknown) {
			m.Halted, m.Status = true, statusUnknown
			log.Error("trading stopped", "err", err)
			return s.save()
		}
		m.Pending = nil
	} else {
		f, err = s.paper(ctx, o)
	}
	if err != nil {
		m.Status = "last order failed: " + err.Error()
		log.Warn("order not executed", "err", err)
		return s.save()
	}
	m.Account.Apply(o, f)
	m.Status = ""
	log.Info("order executed", "quantity", f.Quantity, "amount", f.Amount, "fee", f.Fee)
	return s.save()
}

// paper fills an order at what the live order book would give.
func (s *Session) paper(ctx context.Context, o engine.Order) (engine.Fill, error) {
	book, err := s.api.OrderBook(ctx, s.cfg.Pair, 100)
	if err != nil {
		return engine.Fill{}, err
	}
	price, err := bookPrice(book, o)
	if err != nil {
		return engine.Fill{}, err
	}
	return engine.Simulate(o, s.clock().Unix(), price, s.fee, s.meta), nil
}

// publish writes the report the dashboard shows.
func (s *Session) publish(running bool) error {
	bars := slices.Clone(s.st.Bars)
	if s.forming != nil {
		bars = append(bars, *s.forming)
	}
	series := make([]engine.Series, len(s.st.Strategies))
	for i, m := range s.st.Strategies {
		full := slices.Clone(m.Equity)
		held := m.Held
		if s.forming != nil {
			full = append(full, m.Account.Equity(s.forming.Close))
			if m.Account.Quantity.IsPositive() {
				held++
			}
		}
		series[i] = engine.Series{Result: engine.Result{
			Label: m.Label, Strategy: m.Strategy, Params: s.inst[i].Params, Mode: m.Mode, Status: m.Status, Halted: m.Halted,
			Cash: m.Cash, Trades: m.Account.Trades,
		}, Full: full, Held: held}
	}
	r := &engine.Report{
		ID: s.ReportID(), Name: s.cfg.Name, Kind: engine.KindSession, Pair: s.cfg.Pair, Interval: s.cfg.Interval,
		CreatedAt: s.st.CreatedAt, UpdatedAt: time.Now().UTC(), Running: running, Fee: s.fee.InexactFloat64(),
		Config: s.cfg.Path,
	}
	if err := r.Fill(s.st.Lead, bars, series); err != nil {
		return err
	}
	if s.forming != nil {
		r.To = s.clock().Unix()
	}
	return s.reports.Save(r)
}

// errState means the state could not be saved. Going on would risk forgetting
// an order.
var errState = errors.New("cannot save the session state")

func (s *Session) save() error {
	b, err := json.Marshal(s.st)
	if err == nil {
		err = market.WriteFile(s.path, b)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errState, err)
	}
	return nil
}

// load restores the state, or creates it and returns true.
func (s *Session) load() (bool, error) {
	want := state{Pair: s.cfg.Pair, Interval: s.cfg.Interval, CreatedAt: time.Now().UTC()}
	for i, e := range s.cfg.Strategies {
		params := map[string]any{}
		for k, v := range s.inst[i].Params {
			params[k] = v
		}
		want.Strategies = append(want.Strategies, &member{
			Label: s.inst[i].Label, Strategy: e.Strategy, Params: params, Mode: e.Mode, Cash: e.Cash,
			Account: engine.NewAccount(decimal.NewFromFloat(e.Cash)), Equity: []float64{},
		})
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		s.st = want
		return true, nil
	}
	if err != nil {
		return false, err
	}
	var got state
	if err := json.Unmarshal(b, &got); err != nil {
		return false, fmt.Errorf("%s: %w", s.path, err)
	}
	if !sameSetup(want, got) {
		return false, fmt.Errorf("session %q was started with a different setup. Give the changed session a new name, so results stay comparable", s.cfg.Name)
	}
	s.st = got
	return false, nil
}

func sameSetup(a, b state) bool {
	if a.Pair != b.Pair || a.Interval != b.Interval || len(a.Strategies) != len(b.Strategies) || len(b.Lead) == 0 {
		return false
	}
	for i, x := range a.Strategies {
		y := b.Strategies[i]
		if x.Label != y.Label || x.Strategy != y.Strategy || x.Mode != y.Mode || math.Abs(x.Cash-y.Cash) > 1e-9 || len(x.Params) != len(y.Params) {
			return false
		}
		for k, v := range x.Params {
			if y.Params[k] != v {
				return false
			}
		}
	}
	return true
}
