package agentapi

import (
	"context"
	"net/http"

	"github.com/paulmataruso/easyopen5gs/internal/ranblock"
)

// RANBlockRequest changes the radio block (internal/ranblock). A nil RAT is
// left as it is; By is recorded as who set the block.
type RANBlockRequest struct {
	G4 *bool  `json:"4g,omitempty"`
	G5 *bool  `json:"5g,omitempty"`
	By string `json:"by,omitempty"`
}

// RANBlock reads the radio block with its live check.
func (c *Client) RANBlock(ctx context.Context) (*ranblock.BlockState, error) {
	var out ranblock.BlockState
	err := c.do(ctx, http.MethodGet, "/v1/ran/block", nil, &out)
	return &out, err
}

// SetRANBlock blocks or unblocks the radios' link to the MME (4G) and AMF (5G).
func (c *Client) SetRANBlock(ctx context.Context, in RANBlockRequest) (*ranblock.BlockState, error) {
	var out ranblock.BlockState
	err := c.do(ctx, http.MethodPost, "/v1/ran/block", in, &out)
	return &out, err
}
