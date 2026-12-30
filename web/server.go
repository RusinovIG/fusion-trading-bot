// Package web serves the dashboard. It reads reports, runs backtests and sets up
// paper sessions, which the user starts in a terminal. It has no access to API
// keys and cannot trade.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/strategy"
)

//go:embed static
var static embed.FS

// Server is the dashboard's HTTP handler.
type Server struct {
	Store   market.Store
	Reports engine.Reports
	Log     *slog.Logger

	Configs string                   // folder for new session configs
	Command func(path string) string // shell command that starts a session
	Unlock  func(name string) string // shell command that lets a killed session start again

	busy sync.Mutex
}

// CheckAddr accepts only addresses of this computer: the dashboard has no login.
func CheckAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if !loopback(host) {
		return fmt.Errorf("the dashboard has no login, so it only listens on this computer. Use 127.0.0.1 and an SSH tunnel instead of %q", host)
	}
	return nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/runs", func(w http.ResponseWriter, _ *http.Request) {
		s.reply(w)(s.Reports.List())
	})
	mux.HandleFunc("GET /api/runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.reply(w)(s.Reports.Load(r.PathValue("id")))
	})
	mux.HandleFunc("GET /api/datasets", func(w http.ResponseWriter, _ *http.Request) {
		s.reply(w)(s.Store.List())
	})
	mux.HandleFunc("GET /api/strategies", func(w http.ResponseWriter, _ *http.Request) {
		s.reply(w)(strategy.Definitions(), nil)
	})
	mux.HandleFunc("POST /api/backtests", s.backtest)
	mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, _ *http.Request) {
		s.reply(w)(s.setups())
	})
	mux.HandleFunc("POST /api/sessions", s.newSession)
	return guard(mux)
}

// guard blocks other websites from reaching the dashboard through the browser.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := (&url.URL{Host: r.Host}).Hostname()
		if !loopback(host) {
			http.Error(w, "unexpected host", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "unexpected origin", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// decode reads a JSON body into v and reports whether that worked.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, errors.New("expected JSON"))
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

func (s *Server) backtest(w http.ResponseWriter, r *http.Request) {
	suite := engine.DefaultSuite()
	if !decode(w, r, &suite) {
		return
	}
	if !s.busy.TryLock() {
		fail(w, http.StatusTooManyRequests, errors.New("another backtest is still running"))
		return
	}
	defer s.busy.Unlock()
	reports, err := suite.Run(r.Context(), s.Store)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	ids := []string{}
	for _, rep := range reports {
		if err := s.Reports.Save(rep); err != nil {
			s.reply(w)(nil, err)
			return
		}
		ids = append(ids, rep.ID)
	}
	s.reply(w)(map[string]any{"suite": reports[0].Suite, "ids": ids}, nil)
}

func (s *Server) reply(w http.ResponseWriter) func(any, error) {
	return func(v any, err error) {
		if errors.Is(err, fs.ErrNotExist) {
			fail(w, http.StatusNotFound, errors.New("not found"))
			return
		}
		if err != nil {
			s.Log.Error("request failed", "err", err)
			fail(w, http.StatusInternalServerError, errors.New("internal error, see the log"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}

func fail(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// New returns an http.Server for the dashboard.
func New(addr string, h http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
}
