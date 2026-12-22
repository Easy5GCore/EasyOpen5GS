package api

// POST /link/pair-state: the active EasyIMS node posts its pair's state every few
// seconds, so this core's HA page draws the EasyIMS pair's links as live as
// its own (the heartbeat carries the same report once a minute). It is kept
// in memory only, never written to the database: the heartbeat's copy stays
// the record, and a restart or a switchover simply waits for the next post.

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// livePairMaxAge is how long a posted pair is shown before the heartbeat's
// copy takes over again (EasyIMS stopped posting).
const livePairMaxAge = 30 * time.Second

type livePairStore struct {
	mu     sync.Mutex
	linkID string
	pair   map[string]any
	at     time.Time
}

var livePairs livePairStore

func (st *livePairStore) set(linkID string, p map[string]any, at time.Time) {
	st.mu.Lock()
	st.linkID, st.pair, st.at = linkID, p, at
	st.mu.Unlock()
}

// get is the pair posted for the link, when fresh.
func (st *livePairStore) get(linkID string) (map[string]any, time.Time, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pair == nil || st.linkID != linkID || time.Since(st.at) > livePairMaxAge {
		return nil, time.Time{}, false
	}
	return st.pair, st.at, true
}

func (s *Server) registerLinkPair() {
	type pairIn struct {
		Body struct {
			Pair map[string]any `json:"pair" doc:"The EasyIMS pair, in the heartbeat's status.pair shape (node, nodes, health, service)"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "postLinkPairState", Method: http.MethodPost, Path: "/link/pair-state", Tags: linkTags, DefaultStatus: http.StatusNoContent,
		MaxBodyBytes: 64 << 10,
		Summary:      "EasyIMS's pair state, between heartbeats (every few seconds)",
		Description: "Link token. The active EasyIMS node's HA pair as the heartbeat's status.pair carries it, posted every few seconds so the HA page " +
			"draws the EasyIMS pair's links live. Kept in memory only (30 s), shown as GET /ha/ims link.pair when newer than the heartbeat's."},
		func(ctx context.Context, in *pairIn) (*struct{}, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			if imsPairFrom(in.Body.Pair, nil) == nil {
				return nil, huma.Error422UnprocessableEntity("pair: want node and two distinct nodes a and b")
			}
			livePairs.set(l.ID, in.Body.Pair, time.Now().UTC())
			return nil, nil
		})
}
