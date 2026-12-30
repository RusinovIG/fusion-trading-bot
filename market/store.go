package market

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Store keeps candles as CSV files: <dir>/<PAIR>/<interval>.csv, next to a
// pair.json with the pair's limits. The files are plain, so you can also bring
// your own data.
type Store struct{ Dir string }

var header = []string{"timestamp", "open", "high", "low", "close", "volume"}

// Dataset summarises one stored candle file.
type Dataset struct {
	Pair      string `json:"pair"`
	Interval  string `json:"interval"`
	Bars      int    `json:"bars"`
	From      int64  `json:"from"`
	To        int64  `json:"to"`
	Synthetic bool   `json:"synthetic"`
}

func (s Store) path(pair, interval string) (string, error) {
	if err := ValidPair(pair); err != nil {
		return "", err
	}
	if _, err := Duration(interval); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, pair, interval+".csv"), nil
}

// Load reads candles, oldest first. A missing file is fs.ErrNotExist.
func (s Store) Load(pair, interval string) ([]Candle, error) {
	p, err := s.path(pair, interval)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(bufio.NewReader(f))
	r.FieldsPerRecord = len(header)
	r.ReuseRecord = true
	var out []Candle
	for line := 1; ; line++ {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if line == 1 && rec[0] == header[0] {
			continue
		}
		c, err := parseCandle(rec)
		if err != nil {
			return nil, fmt.Errorf("%s line %d: %w", p, line, err)
		}
		if n := len(out); n > 0 && c.Time <= out[n-1].Time {
			return nil, fmt.Errorf("%s line %d: timestamps must increase", p, line)
		}
		out = append(out, c)
	}
	return out, nil
}

func parseCandle(rec []string) (Candle, error) {
	var c Candle
	t, err := strconv.ParseInt(rec[0], 10, 64)
	if err != nil {
		return c, err
	}
	c.Time = t
	for i, dst := range []*float64{&c.Open, &c.High, &c.Low, &c.Close, &c.Volume} {
		if *dst, err = strconv.ParseFloat(rec[i+1], 64); err != nil {
			return c, err
		}
	}
	if !(c.Low > 0) || c.High < c.Low {
		return c, errors.New("prices must be positive and high must not be below low")
	}
	return c, nil
}

// Save replaces the stored candles.
func (s Store) Save(pair, interval string, cs []Candle) error {
	p, err := s.path(pair, interval)
	if err != nil {
		return err
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(header)
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, c := range cs {
		_ = w.Write([]string{strconv.FormatInt(c.Time, 10), f(c.Open), f(c.High), f(c.Low), f(c.Close), f(c.Volume)})
	}
	w.Flush()
	return WriteFile(p, []byte(b.String()))
}

// LoadMeta returns the stored pair limits, or DefaultMeta if there are none.
func (s Store) LoadMeta(pair string) (Meta, error) {
	if err := ValidPair(pair); err != nil {
		return Meta{}, err
	}
	b, err := os.ReadFile(filepath.Join(s.Dir, pair, "pair.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultMeta(pair), nil
	}
	if err != nil {
		return Meta{}, err
	}
	var m Meta
	return m, json.Unmarshal(b, &m)
}

// SaveMeta stores the pair limits.
func (s Store) SaveMeta(m Meta) error {
	if err := ValidPair(m.Pair.Pair); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(s.Dir, m.Pair.Pair, "pair.json"), b)
}

// List returns every stored dataset.
func (s Store) List() ([]Dataset, error) {
	files, err := filepath.Glob(filepath.Join(s.Dir, "*", "*.csv"))
	if err != nil {
		return nil, err
	}
	out := []Dataset{}
	for _, f := range files {
		pair := filepath.Base(filepath.Dir(f))
		interval := strings.TrimSuffix(filepath.Base(f), ".csv")
		cs, err := s.Load(pair, interval)
		if err != nil || len(cs) == 0 {
			continue // not one of ours
		}
		m, err := s.LoadMeta(pair)
		if err != nil {
			return nil, err
		}
		out = append(out, Dataset{pair, interval, len(cs), cs[0].Time, cs[len(cs)-1].Time, m.Synthetic})
	}
	slices.SortFunc(out, func(a, b Dataset) int {
		if c := strings.Compare(a.Pair, b.Pair); c != 0 {
			return c
		}
		return slices.Index(Intervals, a.Interval) - slices.Index(Intervals, b.Interval)
	})
	return out, nil
}

// WriteFile writes atomically, so readers never see half a file.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
