package web

import (
	"cmp"
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/session"
)

// setup is a paper session that has a config, started or not.
type setup struct {
	ID       string `json:"id"` // of the report it writes once started
	Name     string `json:"name"`
	Pair     string `json:"pair"`
	Interval string `json:"interval"`
	Command  string `json:"command"`
	Unlock   string `json:"unlock"`
}

func (s *Server) describe(c session.Config, path string) setup {
	return setup{ID: session.ReportID(c.Name), Name: c.Name, Pair: c.Pair, Interval: c.Interval, Command: s.Command(path), Unlock: s.Unlock(c.Name)}
}

// setups lists the paper sessions in the config folder, and those that were
// started with a config elsewhere. Live ones are left out: starting those should
// take more than copying a command.
func (s *Server) setups() ([]setup, error) {
	files, err := filepath.Glob(filepath.Join(s.Configs, "*.yaml"))
	if err != nil {
		return nil, err
	}
	out, known := []setup{}, map[string]bool{}
	add := func(path, id string) {
		c, err := session.LoadConfig(path)
		if err != nil || c.HasLive() || id != "" && id != session.ReportID(c.Name) {
			return
		}
		if d := s.describe(c, path); !known[d.ID] {
			known[d.ID] = true
			out = append(out, d)
		}
	}
	for _, f := range files {
		add(f, "")
	}
	started, err := filepath.Glob(filepath.Join(s.Reports.Dir, "session-*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range started {
		if r, err := s.Reports.Load(strings.TrimSuffix(filepath.Base(f), ".json")); err == nil {
			// The first reports didn't name their config. It may be the default one.
			add(cmp.Or(r.Config, session.DefaultConfig), r.ID)
		}
	}
	return out, nil
}

// newSession saves the config of a paper session. The request has no field for
// the mode, so it can't be used to set up live trading.
func (s *Server) newSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string        `json:"name"`
		Pair       string        `json:"pair"`
		Interval   string        `json:"interval"`
		Cash       float64       `json:"cash"`
		Strategies []engine.Spec `json:"strategies"`
	}
	if !decode(w, r, &in) {
		return
	}
	c := session.Config{Name: in.Name, Pair: in.Pair, Interval: in.Interval, Cash: in.Cash, Poll: session.DefaultPoll}
	for _, spec := range in.Strategies {
		c.Strategies = append(c.Strategies, session.Entry{Spec: spec})
	}
	// A session started from a config elsewhere counts as well.
	if _, err := s.Reports.Load(session.ReportID(in.Name)); err == nil {
		fail(w, http.StatusConflict, session.ErrExists)
		return
	}
	path, err := session.WriteConfig(s.Configs, c)
	var file *fs.PathError
	switch {
	case errors.Is(err, session.ErrExists):
		fail(w, http.StatusConflict, err)
	case errors.As(err, &file):
		s.reply(w)(nil, err)
	case err != nil:
		fail(w, http.StatusBadRequest, err)
	default:
		s.reply(w)(s.describe(c, path), nil)
	}
}
