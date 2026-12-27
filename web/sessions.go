package web

import (
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"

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
}

func (s *Server) describe(c session.Config, path string) setup {
	return setup{ID: session.ReportID(c.Name), Name: c.Name, Pair: c.Pair, Interval: c.Interval, Command: s.Command(path)}
}

// setups lists the paper sessions in the config folder. Live ones are left out:
// starting those should take more than copying a command.
func (s *Server) setups() ([]setup, error) {
	files, err := filepath.Glob(filepath.Join(s.Configs, "*.yaml"))
	if err != nil {
		return nil, err
	}
	out := []setup{}
	for _, f := range files {
		if c, err := session.LoadConfig(f); err == nil && !c.HasLive() {
			out = append(out, s.describe(c, f))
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
