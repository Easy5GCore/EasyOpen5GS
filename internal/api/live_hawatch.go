package api

import (
	"context"
	"time"

	"github.com/Easy5GCore/EasyCore-HA/hactl"
	"github.com/Easy5GCore/EasyOpen5GS/internal/live"
)

// haTopics are re-read when this node's role changes.
var haTopics = []string{"status:ha", "status:ha-ims", "status:ha-pairing", "status:ha-operation", "status:cluster", "status:core", "status:overview", "status:easydns"}

// WatchHARole reads this node's HA status file every second and, when its
// role, term, isolation, maintenance mode or running action changes, tells
// the live-status topics at once (the HA controller is a separate daemon,
// so this is the API's only way to see the change before its next poll).
func WatchHARole(ctx context.Context, ctl hactl.Control) {
	type key struct {
		role, node, action  string
		term                uint64
		isolated, maint, ok bool
	}
	var last key
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		st, fresh, err := ctl.ReadStatus()
		k := key{ok: err == nil && fresh}
		if err == nil {
			k.role, k.node, k.term, k.isolated, k.maint = string(st.Role), st.Node, st.Term, st.Isolated, st.Maintenance
			if st.Action != nil {
				k.action = st.Detail
			}
		}
		if k != last {
			last = k
			for _, tp := range haTopics {
				live.Changed(tp)
			}
		}
	}
}
