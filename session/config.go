// Package session runs strategies on live candles, side by side: on paper with
// simulated fills, and optionally one of them with real orders.
package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/market"
)

// DefaultPoll is how often a session asks for new candles.
const DefaultPoll = 15 * time.Second

// DefaultConfig is the config of a session started without naming one.
const DefaultConfig = "configs/paper.yaml"

// Config describes a session.
type Config struct {
	Name       string        `yaml:"name"`
	Pair       string        `yaml:"pair"`
	Interval   string        `yaml:"interval"`
	Poll       time.Duration `yaml:"poll,omitempty"` // how often to ask for new candles
	Cash       float64       `yaml:"cash,omitempty"` // starting cash per strategy, in the quote asset
	Live       LiveLimits    `yaml:"live,omitempty"`
	Strategies []Entry       `yaml:"strategies"`
	Path       string        `yaml:"-"` // the file it was loaded from
}

// Entry is a strategy in a session.
type Entry struct {
	engine.Spec `yaml:",inline"`
	Mode        string  `yaml:"mode,omitempty"` // "paper" (default) or "live"
	Cash        float64 `yaml:"cash,omitempty"` // overrides Config.Cash
}

// LiveLimits protect the live strategy. All are required to trade live.
type LiveLimits struct {
	MaxOrder    float64 `yaml:"max_order"`    // largest buy, in the quote asset
	MaxLoss     float64 `yaml:"max_loss"`     // fraction of the starting cash: sell and stop beyond it
	MaxSlippage float64 `yaml:"max_slippage"` // fraction: skip an order if the book is worse than this
}

// LoadConfig reads and checks a session config.
func LoadConfig(path string) (Config, error) {
	c := Config{Poll: DefaultPoll, Cash: 1000}
	if err := engine.LoadYAML(path, &c); err != nil {
		return c, err
	}
	c.Path = path
	return c, c.Validate()
}

// ErrExists means a session with the same name was set up before.
var ErrExists = errors.New("a session with this name exists already, choose another name")

// WriteConfig checks a config and saves it as <dir>/<name>.yaml. It never
// overwrites a file.
func WriteConfig(dir string, c Config) (string, error) {
	b, err := yaml.Marshal(c)
	if err != nil {
		return "", err
	}
	if err := c.Validate(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, engine.Slug(c.Name)+".yaml")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return "", ErrExists
	}
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	return path, errors.Join(err, f.Close())
}

// ReportID is the id of the report a session with this name writes.
func ReportID(name string) string { return "session-" + engine.Slug(name) }

// Validate fills in defaults and checks the config.
func (c *Config) Validate() error {
	if engine.Slug(c.Name) == "" {
		return errors.New("the session needs a name")
	}
	if err := market.ValidPair(c.Pair); err != nil {
		return err
	}
	if _, err := market.Duration(c.Interval); err != nil {
		return err
	}
	if c.Poll < 5*time.Second {
		return errors.New("poll must be at least 5s, the data does not refresh faster")
	}
	live := 0
	for i := range c.Strategies {
		e := &c.Strategies[i]
		if e.Cash == 0 {
			e.Cash = c.Cash
		}
		if !(e.Cash > 0) {
			return errors.New("cash must be positive")
		}
		switch e.Mode {
		case "":
			e.Mode = engine.ModePaper
		case engine.ModePaper:
		case engine.ModeLive:
			live++
		default:
			return fmt.Errorf("mode must be paper or live, got %q", e.Mode)
		}
	}
	if live > 1 {
		return errors.New("only one strategy per session can be live, so that at most one order per pair is in flight")
	}
	if live == 1 {
		l := c.Live
		if !(l.MaxOrder > 0) || !(l.MaxLoss > 0 && l.MaxLoss < 1) || !(l.MaxSlippage > 0 && l.MaxSlippage < 0.1) {
			return errors.New("a live strategy needs live.max_order, live.max_loss (0 to 1) and live.max_slippage (0 to 0.1)")
		}
	}
	_, err := engine.BuildAll(c.specs())
	return err
}

// HasLive reports whether a strategy trades with real money.
func (c Config) HasLive() bool {
	for _, e := range c.Strategies {
		if e.Mode == engine.ModeLive {
			return true
		}
	}
	return false
}

func (c Config) specs() []engine.Spec {
	out := make([]engine.Spec, len(c.Strategies))
	for i, e := range c.Strategies {
		out[i] = e.Spec
	}
	return out
}
