package web

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/market"
	"github.com/RusinovIG/fusion-trading-bot/session"
	_ "github.com/RusinovIG/fusion-trading-bot/strategy/builtin"
)

func TestServer(t *testing.T) {
	st := market.Store{Dir: t.TempDir()}
	cs, _ := market.Synthetic(1, time.Unix(0, 0), "1d", 100, []market.Regime{{Bars: 400, Vol: 0.02}})
	if err := st.Save("BTC-EUR", "1d", cs); err != nil {
		t.Fatal(err)
	}
	configs := t.TempDir()
	reports := engine.Reports{Dir: t.TempDir()}
	h := (&Server{Store: st, Reports: reports, Log: slog.New(slog.DiscardHandler),
		Configs: configs, Command: func(p string) string { return "run " + p }, Unlock: func(n string) string { return "unlock " + n }}).Handler()
	call := func(method, path, body string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.Background(), method, "http://127.0.0.1:8080"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i < len(header); i += 2 {
			if header[i] == "Host" {
				r.Host = header[i+1]
			}
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	good := `{"name":"t","datasets":[{"pair":"BTC-EUR","interval":"1d","from":"1970-06-01","to":""}],"strategies":[{"strategy":"sma-cross"}]}`

	w := call("POST", "/api/backtests", good, "Origin", "http://127.0.0.1:8080")
	var out struct{ IDs []string }
	if json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 || len(out.IDs) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = call("GET", "/api/runs/"+out.IDs[0], ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"equity"`) {
		t.Errorf("run: %d", w.Code)
	}
	if w = call("GET", "/api/runs", ""); w.Code != 200 || strings.Contains(w.Body.String(), `"equity"`) {
		t.Errorf("list: %d", w.Code)
	}
	for _, p := range []string{"/", "/api/datasets", "/api/strategies"} {
		if w = call("GET", p, ""); w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}

	paper := `{"name":"My: \"test\" #1","pair":"BTC-EUR","interval":"5m","cash":500,"strategies":[{"strategy":"sma-cross","params":{"fast":5}}]}`
	w = call("POST", "/api/sessions", paper)
	var s setup
	if json.Unmarshal(w.Body.Bytes(), &s); w.Code != 200 || s.ID != "session-my-test-1" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	c, err := session.LoadConfig(filepath.Join(configs, "my-test-1.yaml"))
	if err != nil || c.Name != `My: "test" #1` || c.HasLive() || c.Strategies[0].Params["fast"] != 5 || c.Strategies[0].Cash != 500 || c.Poll != session.DefaultPoll {
		t.Fatalf("%v, %+v", err, c)
	}
	if w = call("GET", "/api/sessions", ""); !strings.Contains(w.Body.String(), s.ID) {
		t.Errorf("not listed: %s", w.Body)
	}

	// Sessions started with a config elsewhere can be continued too, but a live
	// one gets no command.
	elsewhere := t.TempDir()
	for name, extra := range map[string]string{"Other": "", "Real": "    mode: live\nlive: {max_order: 10, max_loss: 0.1, max_slippage: 0.01}\n"} {
		path := filepath.Join(elsewhere, name+".yaml")
		text := "name: " + name + "\npair: BTC-EUR\ninterval: 5m\nstrategies:\n  - strategy: dca\n" + extra
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if c, err := session.LoadConfig(path); err != nil || c.HasLive() != (extra != "") {
			t.Fatalf("%v, %+v", err, c)
		}
		if err := reports.Save(&engine.Report{ID: session.ReportID(name), Kind: engine.KindSession, Config: path}); err != nil {
			t.Fatal(err)
		}
	}
	if b := call("GET", "/api/sessions", "").Body.String(); !strings.Contains(b, "run "+filepath.Join(elsewhere, "Other.yaml")) || !strings.Contains(b, "unlock Other") || strings.Contains(b, "Real") || !strings.Contains(b, s.ID) {
		t.Errorf("sessions: %s", b)
	}

	rejected := []struct {
		name string
		code int
		w    *httptest.ResponseRecorder
	}{
		{"other origin", 403, call("POST", "/api/backtests", good, "Origin", "https://evil.example")},
		{"other host", 403, call("GET", "/api/runs", "", "Host", "evil.example")},
		{"form post", 415, call("POST", "/api/backtests", good, "Content-Type", "text/plain")},
		{"path traversal", 400, call("POST", "/api/backtests", strings.Replace(good, "BTC-EUR", "../x", 1))},
		{"same session name", 409, call("POST", "/api/sessions", paper)},
		{"live session", 400, call("POST", "/api/sessions", `{"name":"x","pair":"BTC-EUR","interval":"5m","cash":5,"strategies":[{"strategy":"dca","mode":"live"}]}`)},
		{"session without strategies", 400, call("POST", "/api/sessions", `{"name":"x","pair":"BTC-EUR","interval":"5m","cash":5}`)},
		{"session pair", 400, call("POST", "/api/sessions", `{"name":"x","pair":"../x","interval":"5m","cash":5,"strategies":[{"strategy":"dca"}]}`)},
		{"unknown run", 404, call("GET", "/api/runs/..%2F..%2Fetc", "")},
	}
	for _, r := range rejected {
		if r.w.Code != r.code {
			t.Errorf("%s: got %d, want %d", r.name, r.w.Code, r.code)
		}
	}
	if CheckAddr("0.0.0.0:80") == nil || CheckAddr(":80") == nil || CheckAddr("127.0.0.1:0") != nil {
		t.Error("CheckAddr must accept only loopback addresses")
	}
}
