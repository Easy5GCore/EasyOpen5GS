//go:build !linux

package speedtest

import (
	"context"
	"net"
)

// Listen opens a TCP listener on addr (no IP_FREEBIND off Linux).
func Listen(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp4", addr)
}
