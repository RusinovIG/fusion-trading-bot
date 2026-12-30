// Package session runs strategies on live candles, side by side: on paper with
// simulated fills, and optionally one of them with real orders.
package session

import (
	"errors"
	"fmt"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/market"
)

// Config describes a session.
type Config struct {
	Name       string        `yaml:"name"`
	Pair       string        `yaml:"pair"`
	Interval   string        `yaml:"interval"`
	Poll       time.Duration `yaml:"poll"` // how often to ask for new candles
	Cash       float64       `yaml:"cash"` // starting cash per strategy, in the quote asset
	Live       LiveLimits    `yaml:"live"`
	Strategies []Entry       `yaml:"strategies"`
}

// Entry is a strategy in a session.
type Entry struct {
	engine.Spec `yaml:",inline"`
	Mode        string  `yaml:"mode"` // "paper" (default) or "live"
	Cash        float64 `yaml:"cash"` // overrides Config.Cash
}

// LiveLimits protect the live strategy. All are required to trade live.
type LiveLimits struct {
	MaxOrder    float64 `yaml:"max_order"`    // largest buy, in the quote asset
	MaxLoss     float64 `yaml:"max_loss"`     // fraction of the starting cash: sell and stop beyond it
	MaxSlippage float64 `yaml:"max_slippage"` // fraction: skip an order if the book is worse than this
}

// LoadConfig reads and checks a session config.
func LoadConfig(path string) (Config, error) {
	c := Config{Poll: 15 * time.Second, Cash: 1000}
	if err := engine.LoadYAML(path, &c); err != nil {
		return c, err
	}
	return c, c.Validate()
}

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
