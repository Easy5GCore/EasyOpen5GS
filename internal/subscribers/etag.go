package subscribers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
)

// Optimistic concurrency for API clients: a subscriber's entity tag is a
// hash of what GET /subscribers/{imsi} returns (keys masked, so the tag
// reveals nothing), and writes can require that the stored subscriber
// still has the tag the client read (If-Match).

// ErrPreconditionFailed means the stored subscriber no longer has the
// entity tag the client sent (it changed since the client read it).
var ErrPreconditionFailed = errors.New("the subscriber changed since it was read (If-Match does not match its ETag); read it again")

// ETag is the quoted entity tag of a subscriber as Get returns it.
func ETag(sub *Subscriber) string {
	if sub == nil {
		return ""
	}
	c := *sub
	c.K, c.OPc, c.OP, c.RestartHint = "", "", "", ""
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return `"` + hex.EncodeToString(h[:12]) + `"`
}

// ETagMatches reports whether an If-Match header value matches etag: "*"
// matches any existing subscriber; otherwise any listed tag, with or
// without quotes (a weak W/ prefix is ignored).
func ETagMatches(ifMatch, etag string) bool {
	for _, t := range strings.Split(ifMatch, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag || `"`+strings.Trim(t, `"`)+`"` == etag {
			return true
		}
	}
	return false
}

// UpdateIfMatch is Update when the stored subscriber's ETag matches ifMatch
// ("" skips the check), checked and written under the store's lock.
func (s *Store) UpdateIfMatch(ctx context.Context, imsi, ifMatch string, in SubscriberInput) (*Subscriber, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ifMatch != "" {
		if err := s.match(ctx, imsi, ifMatch); err != nil {
			return nil, err
		}
	}
	return s.update(ctx, imsi, in)
}

// DeleteIfMatch is Delete when the stored subscriber's ETag matches
// ifMatch ("" skips the check).
func (s *Store) DeleteIfMatch(ctx context.Context, imsi, ifMatch string) error {
	if ifMatch == "" {
		return s.Delete(ctx, imsi)
	}
	if !ValidIMSI(imsi) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.match(ctx, imsi, ifMatch); err != nil {
		return err
	}
	c, err := s.collection(ctx)
	if err != nil {
		return err
	}
	return redact(c.Delete(ctx, imsi))
}

func (s *Store) match(ctx context.Context, imsi, ifMatch string) error {
	_, d, err := s.raw(ctx, imsi)
	if err != nil {
		return err
	}
	if !ETagMatches(ifMatch, ETag(masked(d))) {
		return ErrPreconditionFailed
	}
	return nil
}
