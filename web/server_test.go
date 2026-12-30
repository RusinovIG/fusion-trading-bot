package web

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RusinovIG/fusion-trading-bot/engine"
	"github.com/RusinovIG/fusion-trading-bot/market"
	_ "github.com/RusinovIG/fusion-trading-bot/strategy/builtin"
)

func TestServer(t *testing.T) {
	st := market.Store{Dir: t.TempDir()}
	cs, _ := market.Synthetic(1, time.Unix(0, 0), "1d", 100, []market.Regime{{Bars: 400, Vol: 0.02}})
	if err := st.Save("BTC-EUR", "1d", cs); err != nil {
		t.Fatal(err)
	}
	h := (&Server{Store: st, Reports: engine.Reports{Dir: t.TempDir()}, Log: slog.New(slog.DiscardHandler)}).Handler()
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

	rejected := []struct {
		name string
		code int
		w    *httptest.ResponseRecorder
	}{
		{"other origin", 403, call("POST", "/api/backtests", good, "Origin", "https://evil.example")},
		{"other host", 403, call("GET", "/api/runs", "", "Host", "evil.example")},
		{"form post", 415, call("POST", "/api/backtests", good, "Content-Type", "text/plain")},
		{"path traversal", 400, call("POST", "/api/backtests", strings.Replace(good, "BTC-EUR", "../x", 1))},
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
