package api

// POST /link/pair-state: the active EasyIMS node posts its pair's state every few
// seconds, so this core's HA page draws the EasyIMS pair's links as live as
// its own (the heartbeat carries the same report once a minute). It is kept
// in memory only, never written to the database: the heartbeat's copy stays
// the record, and a restart or a switchover simply waits for the next post.

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

// livePairMaxAge is how long a posted pair is shown before the heartbeat's
// copy takes over again (EasyIMS stopped posting).
const livePairMaxAge = 30 * time.Second

type livePairStore struct {
	mu     sync.Mutex
	linkID string
	pair   map[string]any
	at     time.Time
	// switchover: the posting node takes switchovers from the answer
	// (X-EasyCore-Features: switchover).
	switchover bool
}

var livePairs livePairStore

func (st *livePairStore) set(linkID string, p map[string]any, at time.Time, switchover bool) {
	st.mu.Lock()
	st.linkID, st.pair, st.at, st.switchover = linkID, p, at, switchover
	st.mu.Unlock()
}

// fresh: the link's active EasyIMS node posted its pair within
// livePairMaxAge.
func (st *livePairStore) fresh(linkID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pair != nil && st.linkID == linkID && time.Since(st.at) <= livePairMaxAge
}

// canSwitch: fresh, and the posting node takes switchovers.
func (st *livePairStore) canSwitch(linkID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pair != nil && st.linkID == linkID && time.Since(st.at) <= livePairMaxAge && st.switchover
}

// featureSwitchover is the link feature of an EasyIMS that takes
// switchovers from the pair-state answer.
const featureSwitchover = "switchover"

func hasFeature(header, f string) bool {
	for _, x := range strings.Split(header, ",") {
		if strings.EqualFold(strings.TrimSpace(x), f) {
			return true
		}
	}
	return false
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
		Features string `header:"X-EasyCore-Features" required:"false" doc:"What the posting EasyIMS node does with the answer, comma-separated: switchover (it takes the core's switchover of its pair). Older nodes send none"`
		Body     struct {
			Pair map[string]any `json:"pair" doc:"The EasyIMS pair, in the heartbeat's status.pair shape (node, nodes, health, service)"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "postLinkPairState", Method: http.MethodPost, Path: "/link/pair-state", Tags: linkTags,
		MaxBodyBytes: 64 << 10,
		Summary:      "EasyIMS's pair state, between heartbeats (every few seconds)",
		Description: "Link token. The active EasyIMS node's HA pair as the heartbeat's status.pair carries it, posted every few seconds so the HA page " +
			"draws the EasyIMS pair's links live. Kept in memory only (30 s), shown as GET /ha/ims link.pair when newer than the heartbeat's. " +
			"A node that sends X-EasyCore-Features: switchover gets the switchover of its pair the core holds for it, once (POST /ha/cluster/switchover " +
			"with pair ims, from any product's HA diagram): it runs it with the same checks as its own and posts the result to POST /link/switchover-result as soon as its HA controller has accepted it (the release has started)."},
		func(ctx context.Context, in *pairIn) (*struct{ Body LinkPairStateAnswer }, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			if imsPairFrom(in.Body.Pair, nil) == nil {
				return nil, huma.Error422UnprocessableEntity("pair: want node and two distinct nodes a and b")
			}
			sw := l.Peer.Kind == link.PeerEasyIMS && hasFeature(in.Features, featureSwitchover)
			livePairs.set(l.ID, in.Body.Pair, time.Now().UTC(), sw)
			out := &struct{ Body LinkPairStateAnswer }{}
			if sw {
				out.Body.Switchover = s.imsSwitch.take(l.ID, time.Now())
			}
			return out, nil
		})
}
