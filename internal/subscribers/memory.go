package subscribers

import (
	"context"
	"sort"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Memory is an in-memory Collection for tests and demos. Documents are
// stored as BSON bytes, so what comes back has the types MongoDB would
// return.
type Memory struct {
	mu   sync.Mutex
	docs map[string][]byte // imsi -> document
}

// NewMemory returns an empty in-memory collection.
func NewMemory() *Memory { return &Memory{docs: map[string][]byte{}} }

func (m *Memory) decode(b []byte) (bson.D, error) {
	var d bson.D
	return d, bson.Unmarshal(b, &d)
}

// Get implements Collection.
func (m *Memory) Get(_ context.Context, imsi string) (bson.D, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.docs[imsi]
	if !ok {
		return nil, ErrNotFound
	}
	return m.decode(b)
}

// List implements Collection.
func (m *Memory) List(_ context.Context, f ListFilter, offset, limit int) ([]bson.D, int, error) {
	docs, err := m.all()
	if err != nil {
		return nil, 0, err
	}
	out := []bson.D{}
	total := 0
	for _, d := range docs {
		if !f.matches(d) {
			continue
		}
		total++
		if total > offset && len(out) < limit {
			out = append(out, del(d, "security"))
		}
	}
	return out, total, nil
}

// all returns every document, sorted by IMSI.
func (m *Memory) all() ([]bson.D, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.docs))
	for k := range m.docs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]bson.D, 0, len(keys))
	for _, k := range keys {
		d, err := m.decode(m.docs[k])
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

// Facets implements Collection.
func (m *Memory) Facets(context.Context) (*SubscriberFacets, error) {
	docs, err := m.all()
	if err != nil {
		return nil, err
	}
	return facetsOf(docs), nil
}

// Insert implements Collection.
func (m *Memory) Insert(_ context.Context, doc bson.D) error {
	b, err := bson.Marshal(doc)
	if err != nil {
		return err
	}
	imsi := str(doc, "imsi")
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.docs[imsi]; ok {
		return ErrExists
	}
	m.docs[imsi] = b
	return nil
}

// Replace implements Collection.
func (m *Memory) Replace(_ context.Context, imsi string, doc bson.D) error {
	b, err := bson.Marshal(doc)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.docs[imsi]; !ok {
		return ErrNotFound
	}
	delete(m.docs, imsi)
	m.docs[str(doc, "imsi")] = b
	return nil
}

// Delete implements Collection.
func (m *Memory) Delete(_ context.Context, imsi string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.docs[imsi]; !ok {
		return ErrNotFound
	}
	delete(m.docs, imsi)
	return nil
}

// Raw returns a stored document as MongoDB would return it (tests).
func (m *Memory) Raw(imsi string) (bson.D, bool) {
	d, err := m.Get(context.Background(), imsi)
	return d, err == nil
}

// Put stores a raw document (tests: documents other tools wrote).
func (m *Memory) Put(doc bson.D) error {
	b, err := bson.Marshal(doc)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs[str(doc, "imsi")] = b
	return nil
}
