package market

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"time"
)

// Source provides candles. *fusion.Client implements it.
type Source interface {
	Candles(ctx context.Context, pair, interval string, to time.Time, limit int) ([]Candle, error)
}

// maxPage is the most bars the API returns per request.
const maxPage = 1440

// FetchBack downloads closed candles that open at or after since, walking back
// from to. If it fails half way it returns what it has, which always reaches up
// to to without a hole.
func FetchBack(ctx context.Context, src Source, pair, interval string, since, to time.Time, progress func(oldest time.Time, bars int)) ([]Candle, error) {
	d, err := Duration(interval)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var out []Candle
	for {
		page, err := src.Candles(ctx, pair, interval, to, maxPage)
		if err != nil {
			return out, err
		}
		page = slices.Clone(page)
		slices.SortFunc(page, func(a, b Candle) int { return int(a.Time - b.Time) })
		full := len(page) >= maxPage
		// Drop the bar in progress and anything we already have.
		page = slices.DeleteFunc(page, func(c Candle) bool {
			return c.Time+int64(d/time.Second) > now.Unix() || (len(out) > 0 && c.Time >= out[0].Time)
		})
		if len(page) == 0 {
			return out, nil
		}
		oldest := page[0].Time
		out = append(Slice(page, since, time.Time{}), out...)
		if progress != nil {
			progress(time.Unix(oldest, 0).UTC(), len(out))
		}
		if !full || oldest <= since.Unix() {
			return out, nil
		}
		to = time.Unix(oldest-1, 0)
	}
}

// Sync brings the stored candles up to date and extends them back to since. It
// only downloads what is missing.
func Sync(ctx context.Context, src Source, st Store, pair, interval string, since time.Time, progress func(time.Time, int)) ([]Candle, error) {
	have, err := st.Load(pair, interval)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if len(have) == 0 {
		cs, err := FetchBack(ctx, src, pair, interval, since, time.Now(), progress)
		return cs, errors.Join(err, saveIfAny(st, pair, interval, cs))
	}
	newer, err := FetchBack(ctx, src, pair, interval, time.Unix(have[len(have)-1].Time+1, 0), time.Now(), progress)
	if err != nil {
		return have, err // saving now would leave a hole
	}
	have = append(have, newer...)
	if since.Unix() < have[0].Time {
		var older []Candle
		older, err = FetchBack(ctx, src, pair, interval, since, time.Unix(have[0].Time-1, 0), progress)
		have = append(older, have...)
	}
	return have, errors.Join(err, saveIfAny(st, pair, interval, have))
}

func saveIfAny(st Store, pair, interval string, cs []Candle) error {
	if len(cs) == 0 {
		return nil
	}
	return st.Save(pair, interval, cs)
}
