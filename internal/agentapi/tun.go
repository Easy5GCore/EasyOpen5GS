package agentapi

import (
	"context"
	"net/http"
)

// TunSyncRequest says which queue mode the UE TUN (ogstun) must have: the
// UPF's native backend needs a multi-queue device, the socket backend a
// single-queue one.
type TunSyncRequest struct {
	MultiQueue bool `json:"multi_queue"`
	// DryRun only reports whether the device is in the other mode.
	DryRun bool `json:"dry_run,omitempty"`
}

// TunSyncResponse reports the device as found and whether it was deleted
// (systemd-networkd creates it again, in the right mode, on its next reload).
type TunSyncResponse struct {
	Existed    bool `json:"existed"`
	MultiQueue bool `json:"multi_queue"`
	// Mismatch: the device exists in the other mode.
	Mismatch bool `json:"mismatch"`
	Deleted  bool `json:"deleted"`
}

// TunSync deletes ogstun when its queue mode differs from the one asked for.
func (c *Client) TunSync(ctx context.Context, multiQueue, dryRun bool) (*TunSyncResponse, error) {
	var out TunSyncResponse
	err := c.do(ctx, http.MethodPost, "/v1/core/tun-sync", TunSyncRequest{MultiQueue: multiQueue, DryRun: dryRun}, &out)
	return &out, err
}
