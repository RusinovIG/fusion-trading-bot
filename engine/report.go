package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
)

// Report kinds and strategy modes.
const (
	KindBacktest = "backtest"
	KindSession  = "session"

	ModeBacktest = "backtest"
	ModePaper    = "paper"
	ModeLive     = "live"
)

// MaxStrategies per report: more lines than this cannot be told apart.
const MaxStrategies = 8

// maxPoints limits the size of a report. Longer runs are grouped into wider
// candles for display. Metrics always use every candle.
const maxPoints = 3000

// Report is one comparison: several strategies over the same candles. Backtests
// and live sessions both produce it, so the dashboard shows them the same way.
type Report struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Suite       string    `json:"suite,omitempty"` // groups runs of one suite
	Kind        string    `json:"kind"`
	Pair        string    `json:"pair"`
	Interval    string    `json:"interval"`
	Synthetic   bool      `json:"synthetic"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Running     bool      `json:"running"`
	Fee         float64   `json:"fee"`
	Slippage    float64   `json:"slippage"`
	From        int64     `json:"from"`
	To          int64     `json:"to"` // close of the last candle
	BarCount    int       `json:"barCount"`
	BarSeconds  int64     `json:"barSeconds"` // width of one entry in Bars
	Market      float64   `json:"market"`     // price change over the period
	Strategies  []Result  `json:"strategies"`
	Bars        []Bar     `json:"bars,omitempty"`
	Lead        int       `json:"lead"` // entries in Bars before the start, for context
	Description string    `json:"description,omitempty"`
	Config      string    `json:"config,omitempty"` // file a session was started with
}

// Bar is a candle for display.
type Bar = market.Candle

// Result is one strategy's part of a report. Equity and Drawdown have one entry
// per Bar after Lead.
type Result struct {
	Label    string          `json:"label"`
	Strategy string          `json:"strategy"`
	Params   strategy.Params `json:"params"`
	Mode     string          `json:"mode"`
	Status   string          `json:"status,omitempty"`
	Halted   bool            `json:"halted,omitempty"`
	Cash     float64         `json:"cash"` // starting cash
	Metrics  Metrics         `json:"metrics"`
	Equity   []float64       `json:"equity,omitempty"`
	Drawdown []float64       `json:"drawdown,omitempty"`
	Trades   []Trade         `json:"trades,omitempty"`
}

// Series is the full-resolution input for a Result.
type Series struct {
	Result
	Full []float64 // equity at every candle
	Held int       // candles with an open position
}

// Fill computes metrics and the display data from full-resolution series.
func (r *Report) Fill(lead, bars []market.Candle, series []Series) error {
	step, err := market.Duration(r.Interval)
	if err != nil {
		return err
	}
	k := (len(bars) + maxPoints - 1) / maxPoints
	k = max(k, 1)
	r.BarSeconds = int64(step/time.Second) * int64(k)
	r.BarCount = len(bars)
	leadBars := group(lead, k)
	r.Lead = len(leadBars)
	r.Bars = append(leadBars, group(bars, k)...)
	if len(bars) > 0 {
		r.From = bars[0].Time
		r.To = bars[len(bars)-1].Time + int64(step/time.Second)
		r.Market = bars[len(bars)-1].Close/bars[0].Open - 1
	}
	r.Strategies = make([]Result, len(series))
	for i, s := range series {
		if len(s.Full) != len(bars) {
			return fmt.Errorf("%s: %d equity points for %d candles", s.Label, len(s.Full), len(bars))
		}
		res := s.Result
		res.Metrics = Measure(res.Cash, s.Full, s.Held, res.Trades, step)
		peak := res.Cash
		for from := 0; from < len(s.Full); from += k {
			to := min(from+k, len(s.Full))
			worst := 0.0
			for _, e := range s.Full[from:to] {
				peak = max(peak, e)
				worst = min(worst, e/peak-1)
			}
			res.Equity = append(res.Equity, round(s.Full[to-1], 1e4))
			res.Drawdown = append(res.Drawdown, round(worst, 1e6))
		}
		r.Strategies[i] = res
	}
	return nil
}

func round(v, scale float64) float64 { return math.Round(v*scale) / scale }

// group merges every k candles into one.
func group(cs []market.Candle, k int) []Bar {
	out := make([]Bar, 0, len(cs)/k+1)
	for from := 0; from < len(cs); from += k {
		part := cs[from:min(from+k, len(cs))]
		b := part[0]
		for _, c := range part[1:] {
			b.High, b.Low, b.Close = max(b.High, c.High), min(b.Low, c.Low), c.Close
			b.Volume += c.Volume
		}
		out = append(out, b)
	}
	return out
}

// Reports stores reports as JSON files.
type Reports struct{ Dir string }

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,120}$`)

// Save writes a report.
func (s Reports) Save(r *Report) error {
	if !idPattern.MatchString(r.ID) {
		return fmt.Errorf("invalid report id %q", r.ID)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return market.WriteFile(filepath.Join(s.Dir, r.ID+".json"), b)
}

// Load reads a report. An unknown id is fs.ErrNotExist.
func (s Reports) Load(id string) (*Report, error) {
	if !idPattern.MatchString(id) {
		return nil, fs.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, id+".json"))
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("report %s: %w", id, err)
	}
	return &r, nil
}

// List returns all reports, newest first, without candles, equity and trades.
func (s Reports) List() ([]*Report, error) {
	files, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out := []*Report{}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok {
			continue
		}
		r, err := s.Load(id)
		if err != nil {
			continue // not a report, or removed meanwhile
		}
		r.Bars = nil
		for i := range r.Strategies {
			r.Strategies[i].Equity, r.Strategies[i].Drawdown, r.Strategies[i].Trades = nil, nil, nil
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b *Report) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return out, nil
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns a name into something usable in file names and URLs.
func Slug(s string) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	return s[:min(len(s), 50)]
}
