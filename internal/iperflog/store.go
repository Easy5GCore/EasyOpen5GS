package iperflog

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Store keeps results and the retention settings.
type Store interface {
	// Insert stores r (its ID is ignored) and returns the new ID.
	Insert(ctx context.Context, r Result) (uint64, error)
	// List returns the matching results newest first (without the raw JSON),
	// the number that match, and one page of them (limit <= 0: all).
	List(ctx context.Context, f Filter, offset, limit int) ([]Result, int, error)
	// Get returns one result with its raw JSON; ErrNotFound.
	Get(ctx context.Context, id uint64) (*Result, error)
	// Delete removes the results and returns how many existed.
	Delete(ctx context.Context, ids []uint64) (int, error)
	// Prune deletes results older than cutoff (zero: none) and, beyond
	// maxCount (0: no limit), the oldest ones. It returns how many went.
	Prune(ctx context.Context, cutoff time.Time, maxCount int) (int, error)
	// Settings and SetSettings read and write the retention limits.
	Settings(ctx context.Context) (Settings, error)
	SetSettings(ctx context.Context, s Settings) error
}

// MemStore is an in-memory Store (the reference for the filter semantics; the
// SQL store is checked against the same tests when a database is given).
type MemStore struct {
	mu   sync.Mutex
	next uint64
	rows []Result
	set  *Settings
}

func (m *MemStore) Insert(_ context.Context, r Result) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	r.ID = m.next
	m.rows = append(m.rows, r)
	return r.ID, nil
}

func sorted(rs []Result) {
	sort.SliceStable(rs, func(i, j int) bool {
		if !rs[i].Time.Equal(rs[j].Time) {
			return rs[i].Time.After(rs[j].Time)
		}
		return rs[i].ID > rs[j].ID
	})
}

func (m *MemStore) List(_ context.Context, f Filter, offset, limit int) ([]Result, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Result
	for _, r := range m.rows {
		if f.Match(r) {
			r.Raw = ""
			out = append(out, r)
		}
	}
	sorted(out)
	total := len(out)
	if offset > len(out) {
		offset = len(out)
	}
	out = out[offset:]
	if limit > 0 && limit < len(out) {
		out = out[:limit]
	}
	return out, total, nil
}

func (m *MemStore) Get(_ context.Context, id uint64) (*Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.rows {
		if r.ID == id {
			return &r, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemStore) Delete(_ context.Context, ids []uint64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	drop := map[uint64]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	n := 0
	keep := m.rows[:0]
	for _, r := range m.rows {
		if drop[r.ID] {
			n++
			continue
		}
		keep = append(keep, r)
	}
	m.rows = keep
	return n, nil
}

func (m *MemStore) Prune(_ context.Context, cutoff time.Time, maxCount int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	before := len(m.rows)
	if !cutoff.IsZero() {
		keep := m.rows[:0]
		for _, r := range m.rows {
			if !r.Time.Before(cutoff) {
				keep = append(keep, r)
			}
		}
		m.rows = keep
	}
	if maxCount > 0 && len(m.rows) > maxCount {
		sorted(m.rows)
		m.rows = m.rows[:maxCount]
	}
	return before - len(m.rows), nil
}

func (m *MemStore) Settings(context.Context) (Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.set == nil {
		return DefaultSettings(), nil
	}
	return *m.set, nil
}

func (m *MemStore) SetSettings(_ context.Context, s Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set = &s
	return nil
}
