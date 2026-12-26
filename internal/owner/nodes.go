package owner

import (
	"context"
	"fmt"
)

// NodePin is one node of this core as EasyManager pins it.
type NodePin struct {
	Letter      string `json:"letter" enum:"a,b" doc:"The node: a or b (a single core is a)"`
	Name        string `json:"name" doc:"The node's host name"`
	URL         string `json:"url" doc:"https://address:port of the node's API"`
	Fingerprint string `json:"fingerprint" doc:"SHA-256 of the node's own API leaf certificate, colon-hex uppercase"`
	// SPKI and the next pin are read live, not stored: the key survives renewals, the fingerprint does not.
	SPKI            string `json:"spki,omitempty" required:"false" doc:"SHA-256 of the node's API public key: pin this one, it survives the automatic renewals"`
	NextSPKI        string `json:"next_spki,omitempty" required:"false" doc:"The staged key (POST /system/tls/stage), not served yet: record it and acknowledge it with POST /owner/pins/ack"`
	NextFingerprint string `json:"next_fingerprint,omitempty" required:"false" doc:"SHA-256 of the staged leaf certificate"`
}

// PutNode records this node's own row (idempotent; it reports whether the row changed).
func (s *Service) PutNode(ctx context.Context, n NodePin) (bool, error) {
	if n.Letter != "a" && n.Letter != "b" {
		return false, fmt.Errorf("%w: node letter is a or b", ErrInvalid)
	}
	var cur NodePin
	err := s.o.DB.QueryRowContext(ctx, `SELECT letter, name, url, fingerprint FROM owner_nodes WHERE letter = ?`, n.Letter).
		Scan(&cur.Letter, &cur.Name, &cur.URL, &cur.Fingerprint)
	if err == nil && cur.Letter == n.Letter && cur.Name == n.Name && cur.URL == n.URL && cur.Fingerprint == n.Fingerprint {
		return false, nil
	}
	_, err = s.o.DB.ExecContext(ctx, `REPLACE INTO owner_nodes (letter, name, url, fingerprint, updated_at) VALUES (?,?,?,?,?)`,
		n.Letter, n.Name, n.URL, n.Fingerprint, s.now())
	return err == nil, err
}

// Nodes are the nodes that have written their rows, a first.
func (s *Service) Nodes(ctx context.Context) ([]NodePin, error) {
	rows, err := s.o.DB.QueryContext(ctx, `SELECT letter, name, url, fingerprint FROM owner_nodes ORDER BY letter`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NodePin{}
	for rows.Next() {
		var n NodePin
		if err := rows.Scan(&n.Letter, &n.Name, &n.URL, &n.Fingerprint); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
