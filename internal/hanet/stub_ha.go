//go:build hastub

// Package hanet is a PLACEHOLDER (build tag hastub, never shipped) so that
// the controller's command builds before the real package is merged from
// feat/ha-network. Delete this file when merging the real hanet.
package hanet

import (
	"errors"

	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
)

// New is the placeholder of the real constructor: it always fails.
func New(node hanode.Node) (ha.Network, error) {
	return nil, errors.New("hanet: placeholder build (hastub): the network part is not built in")
}
