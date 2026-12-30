// Command fusionbot backtests, paper trades and trades strategies on Bitpanda
// Fusion, and shows how they compare.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/fusion"
	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/session"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
	_ "github.com/RusinovIG/fusion-trading-bot/strategy/builtin"
	"github.com/RusinovIG/fusion-trading-bot/web"
)

const usage = `Usage: fusionbot <command> [flags]

  demo         generate synthetic data, compare the example strategies, open the dashboard
  fetch        download candles              (needs FUSION_API_KEY)
  backtest     run a suite from a config file
  serve        open the dashboard
  session      run strategies on live prices (needs FUSION_API_KEY)
  strategies   list strategies and their parameters

Run "fusionbot <command> -h" for the flags of a command.
`

const (
	readKey  = "FUSION_API_KEY"
	tradeKey = "FUSION_TRADE_API_KEY"
)

type app struct {
	flags                *flag.FlagSet
	data, runs, stateDir string
	configs              string
	log                  *slog.Logger
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	commands := map[string]func(context.Context, *app, []string) error{
		"demo": demo, "fetch": fetch, "backtest": backtest, "serve": serve, "session": runSession, "strategies": strategies,
	}
	name := os.Args[1]
	run, ok := commands[name]
	if !ok {
		if name == "help" || name == "-h" || name == "--help" {
			fmt.Print(usage)
			return
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", name, usage)
		os.Exit(2)
	}
	ctx, stop := untilStopped()
	defer stop()
	a := &app{flags: flag.NewFlagSet(name, flag.ExitOnError), log: slog.New(slog.NewTextHandler(os.Stderr, nil))}
	a.flags.StringVar(&a.data, "data", "data", "folder for candles")
	a.flags.StringVar(&a.runs, "runs", "runs", "folder for results")
	a.flags.StringVar(&a.stateDir, "state", "state", "folder for session state")
	a.flags.StringVar(&a.configs, "configs", "configs/local", "folder for sessions set up in the dashboard")
	if err := run(ctx, a, os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		stop()
		os.Exit(1)
	}
}

// untilStopped returns a context that ends with Ctrl+C, a request to terminate,
// or the terminal being closed, so that a session can always finish cleanly.
func untilStopped() (context.Context, context.CancelFunc) {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup asks to go on without the terminal
		signals = append(signals, syscall.SIGHUP)
	}
	// Whatever reads the output, for example tee, may be gone first. Writing to it
	// must not kill the program before it has finished.
	signal.Ignore(syscall.SIGPIPE)
	return signal.NotifyContext(context.Background(), signals...)
}

func (a *app) store() market.Store     { return market.Store{Dir: a.data} }
func (a *app) reports() engine.Reports { return engine.Reports{Dir: a.runs} }

func (a *app) parse(args []string) error {
	_ = a.flags.Parse(args) // exits on error
	if a.flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", a.flags.Arg(0))
	}
	return nil
}

func client(env string) (*fusion.Client, error) {
	key := os.Getenv(env)
	if key == "" {
		return nil, fmt.Errorf("set %s to a Fusion API key. Create one on the Fusion tab at https://app.bitpanda.com/my-account/apikey", env)
	}
	return fusion.New(key), nil
}

func demo(ctx context.Context, a *app, args []string) error {
	addr := a.flags.String("addr", "127.0.0.1:8080", "dashboard address")
	if err := a.parse(args); err != nil {
		return err
	}
	start := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
	sets := []struct {
		pair, name string
		seed       uint64
		regimes    []market.Regime
	}{
		{"TREND-DEMO", "Long trends", 11, []market.Regime{{Bars: 250, Drift: .004, Vol: .022}, {Bars: 200, Drift: -.004, Vol: .025}, {Bars: 300, Drift: .0045, Vol: .022}, {Bars: 150, Drift: -.003, Vol: .025}}},
		{"RANGE-DEMO", "Sideways", 5, []market.Regime{{Bars: 900, Vol: .025, Pull: .05}}},
		{"CRASH-DEMO", "Rise and crash", 23, []market.Regime{{Bars: 450, Drift: .003, Vol: .02}, {Bars: 60, Drift: -.018, Vol: .045}, {Bars: 390, Drift: .0005, Vol: .025}}},
	}
	suite := engine.DefaultSuite()
	suite.Name = "Demo"
	suite.Strategies = []engine.Spec{
		{Strategy: "buy-and-hold"}, {Strategy: "sma-cross"}, {Strategy: "rsi-reversion"}, {Strategy: "breakout"}, {Strategy: "dca"},
	}
	for _, s := range sets {
		cs, err := market.Synthetic(s.seed, start, "1d", 100, s.regimes)
		if err != nil {
			return err
		}
		m := market.DefaultMeta(s.pair)
		m.Synthetic = true
		if err := errors.Join(a.store().Save(s.pair, "1d", cs), a.store().SaveMeta(m)); err != nil {
			return err
		}
		suite.Datasets = append(suite.Datasets, engine.Range{Pair: s.pair, Interval: "1d", Name: s.name})
	}
	if err := runSuite(ctx, a, suite, os.Stdout); err != nil {
		return err
	}
	return a.dashboard(ctx, *addr)
}

func fetch(ctx context.Context, a *app, args []string) error {
	pairs := a.flags.String("pair", "BTC-EUR", "one or more pairs, separated by commas")
	interval := a.flags.String("interval", "1d", "candle size: "+strings.Join(market.Intervals, ", "))
	since := a.flags.String("since", "2022-01-01", "how far back to go")
	if err := a.parse(args); err != nil {
		return err
	}
	from, err := time.Parse(time.DateOnly, *since)
	if err != nil {
		return fmt.Errorf("--since must look like 2022-01-31: %w", err)
	}
	c, err := client(readKey)
	if err != nil {
		return err
	}
	for _, pair := range strings.Split(*pairs, ",") {
		p, err := c.Pair(ctx, pair)
		if err != nil {
			return err
		}
		if err := a.store().SaveMeta(market.Meta{Pair: p}); err != nil {
			return err
		}
		cs, err := market.Sync(ctx, c, a.store(), pair, *interval, from, func(oldest time.Time, bars int) {
			fmt.Fprintf(os.Stderr, "\r%s %s: %d candles, back to %s ", pair, *interval, bars, oldest.Format(time.DateOnly))
		})
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		if len(cs) == 0 {
			return fmt.Errorf("no candles for %s %s since %s", pair, *interval, *since)
		}
		fmt.Printf("%s %s: %d candles stored, %s to %s\n", pair, *interval, len(cs),
			time.Unix(cs[0].Time, 0).UTC().Format(time.DateOnly), time.Unix(cs[len(cs)-1].Time, 0).UTC().Format(time.DateOnly))
	}
	return nil
}

func backtest(ctx context.Context, a *app, args []string) error {
	path := a.flags.String("config", "configs/baseline.yaml", "suite to run")
	if err := a.parse(args); err != nil {
		return err
	}
	suite := engine.DefaultSuite()
	if err := engine.LoadYAML(*path, &suite); err != nil {
		return err
	}
	if err := runSuite(ctx, a, suite, os.Stdout); err != nil {
		return err
	}
	fmt.Println(`Run "fusionbot serve" to see the charts.`)
	return nil
}

func runSuite(ctx context.Context, a *app, suite engine.Suite, out io.Writer) error {
	reports, err := suite.Run(ctx, a.store())
	if err != nil {
		return err
	}
	for _, r := range reports {
		if err := a.reports().Save(r); err != nil {
			return err
		}
		note := ""
		if r.Synthetic {
			note = ", synthetic data"
		}
		fmt.Fprintf(out, "%s %s, %s to %s, market %+.1f%%%s\n", r.Pair, r.Interval, time.Unix(r.From, 0).UTC().Format(time.DateOnly),
			time.Unix(r.To, 0).UTC().Format(time.DateOnly), r.Market*100, note)
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
		fmt.Fprintln(w, "strategy\treturn\tmax drawdown\tSharpe\ttrades\tfees\t")
		for _, s := range r.Strategies {
			sharpe := "-"
			if s.Metrics.Sharpe != nil {
				sharpe = fmt.Sprintf("%.2f", *s.Metrics.Sharpe)
			}
			fmt.Fprintf(w, "%s\t%+.1f%%\t%.1f%%\t%s\t%d\t%.2f\t\n", s.Label, s.Metrics.Return*100, s.Metrics.MaxDrawdown*100, sharpe, s.Metrics.Trades, s.Metrics.Fees)
		}
		w.Flush()
		fmt.Fprintln(out)
	}
	return nil
}

func serve(ctx context.Context, a *app, args []string) error {
	addr := a.flags.String("addr", "127.0.0.1:8080", "dashboard address")
	if err := a.parse(args); err != nil {
		return err
	}
	return a.dashboard(ctx, *addr)
}

// dashboard serves until ctx is cancelled.
func (a *app) dashboard(ctx context.Context, addr string) error {
	if err := web.CheckAddr(addr); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := web.New(addr, (&web.Server{
		Store: a.store(), Reports: a.reports(), Log: a.log, Configs: a.configs, Command: a.sessionCommand,
		Unlock: func(name string) string { return "rm -f " + shellQuote(session.LockPath(a.stateDir, name)) },
	}).Handler())
	go func() {
		<-ctx.Done()
		short, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(short)
	}()
	fmt.Printf("Dashboard: http://%s (Ctrl+C to stop)\n", ln.Addr())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// sessionCommand is what to type to start a session whose results this
// dashboard shows.
func (a *app) sessionCommand(path string) string {
	args := []string{os.Args[0], "session", "--config", path, "--addr", ""}
	for _, name := range []string{"runs", "state"} {
		if f := a.flags.Lookup(name); f.Value.String() != f.DefValue {
			args = append(args, "--"+name, f.Value.String())
		}
	}
	for i, s := range args {
		args[i] = shellQuote(s)
	}
	return strings.Join(args, " ")
}

func shellQuote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runSession(ctx context.Context, a *app, args []string) error {
	path := a.flags.String("config", session.DefaultConfig, "session to run")
	addr := a.flags.String("addr", "127.0.0.1:8080", `dashboard address, "" for none`)
	allow := a.flags.Bool("live", false, "allow strategies with mode: live to trade with real money")
	if err := a.parse(args); err != nil {
		return err
	}
	cfg, err := session.LoadConfig(*path)
	if err != nil {
		return err
	}
	c, err := client(readKey)
	if err != nil {
		return err
	}
	var trader session.Trader // stays nil on paper, so there is nothing that could place an order
	if cfg.HasLive() {
		if !*allow {
			return errors.New("this config has a live strategy. Add --live to trade with real money, or set its mode to paper")
		}
		t, err := client(tradeKey)
		if err != nil {
			return err
		}
		trader = t
		a.log.Warn("LIVE TRADING: orders use real money", "pair", cfg.Pair, "max_order", cfg.Live.MaxOrder, "max_loss", cfg.Live.MaxLoss)
	}
	s, err := session.New(cfg, c, trader, a.stateDir, a.reports(), a.log)
	if err != nil {
		return err
	}
	if *addr != "" {
		if err := web.CheckAddr(*addr); err != nil {
			return err
		}
		go func() {
			// Trading goes on without the dashboard, for example if the port is taken.
			if err := a.dashboard(ctx, *addr); err != nil {
				a.log.Warn("the dashboard is not available", "err", err)
			}
		}()
	}
	return s.Run(ctx)
}

func strategies(_ context.Context, a *app, args []string) error {
	if err := a.parse(args); err != nil {
		return err
	}
	for _, d := range strategy.Definitions() {
		fmt.Printf("%s\n  %s\n", d.Name, d.Description)
		for _, p := range d.Params {
			fmt.Printf("    %-12s %s (default %g, %g to %g)\n", p.Name, p.Description, p.Default, p.Min, p.Max)
		}
		fmt.Println()
	}
	return nil
}
