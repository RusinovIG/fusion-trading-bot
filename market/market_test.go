package market

import (
	"context"
	"testing"
	"time"
)

// fakeSource serves hourly candles from first until now, including one in progress.
type fakeSource struct {
	first int64
	calls int
}

func (f *fakeSource) Candles(_ context.Context, _, _ string, to time.Time, limit int) ([]Candle, error) {
	f.calls++
	var out []Candle
	for t := to.Unix() / 3600 * 3600; t >= f.first && len(out) < limit; t -= 3600 {
		out = append([]Candle{{Time: t, Open: 1, High: 2, Low: 1, Close: 2}}, out...)
	}
	return out, nil
}

func checkHourly(t *testing.T, cs []Candle, first int64) {
	t.Helper()
	if cs[0].Time != first {
		t.Fatalf("starts at %d, want %d", cs[0].Time, first)
	}
	for i := 1; i < len(cs); i++ {
		if cs[i].Time-cs[i-1].Time != 3600 {
			t.Fatalf("hole at %d", i)
		}
	}
	if end := cs[len(cs)-1].Time + 3600; end > time.Now().Unix() {
		t.Fatal("includes the candle in progress")
	}
}

func TestSync(t *testing.T) {
	st := Store{t.TempDir()}
	now := time.Now().Unix() / 3600 * 3600
	src := &fakeSource{first: now - 5000*3600}
	ctx := context.Background()

	since := now - 2000*3600
	cs, err := Sync(ctx, src, st, "BTC-EUR", "1h", time.Unix(since, 0), nil)
	if err != nil {
		t.Fatal(err)
	}
	checkHourly(t, cs, since)

	// Nothing new: one cheap request.
	src.calls = 0
	if _, err = Sync(ctx, src, st, "BTC-EUR", "1h", time.Unix(since, 0), nil); err != nil || src.calls != 1 {
		t.Fatalf("%v after %d calls", err, src.calls)
	}

	// Extend back, past the oldest data there is.
	if _, err = Sync(ctx, src, st, "BTC-EUR", "1h", time.Unix(0, 0), nil); err != nil {
		t.Fatal(err)
	}
	stored, err := st.Load("BTC-EUR", "1h")
	if err != nil {
		t.Fatal(err)
	}
	checkHourly(t, stored, src.first)

	ds, err := st.List()
	if err != nil || len(ds) != 1 || ds[0].Bars != len(stored) {
		t.Fatalf("%v, %v", ds, err)
	}
}

func TestStoreRejectsPaths(t *testing.T) {
	st := Store{t.TempDir()}
	for _, p := range []string{"../x-EUR", "BTC/EUR", "", "BTC"} {
		if _, err := st.Load(p, "1h"); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if _, err := st.Load("BTC-EUR", "../1h"); err == nil {
		t.Error("accepted a bad interval")
	}
}
