package network

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ErrNoModel means no network configuration was ever confirmed, so there is
// nothing for a role to render.
var ErrNoModel = errors.New("no network configuration has been confirmed yet")

// RoleFiles renders what a role of an HA node needs: frr.conf for the role
// and cost (the same renderer and inputs as a deployment, so a later
// deployment's delta keeps them), and the floating addresses by persistent
// file. Secrets are substituted, so the result never leaves the controller.
func (s *Service) RoleFiles(ctx context.Context, h HA) (RoleFiles, error) {
	m, err := s.saved(ctx)
	if err != nil {
		return RoleFiles{}, err
	}
	if m == nil {
		return RoleFiles{}, ErrNoModel
	}
	out := RoleFiles{Floating: h.FloatingFiles(*m)}
	if m.Routing == nil {
		return out, nil
	}
	files := RenderFRR(*m, FRRInput{Guard: guardExtra(*m, Admin{}), ExporterPort: s.exporterPort(ctx), HA: &h})
	names := SecretPlaceholders(files.Conf)
	values := map[string]string{}
	if len(names) > 0 {
		if s.secrets == nil {
			return RoleFiles{}, errors.New("the secret store is not connected to the network service")
		}
		slices.Sort(names)
		if values, err = s.secrets.GetMany(ctx, names); err != nil {
			return RoleFiles{}, err
		}
	}
	conf, missing := SubstituteSecrets(files.Conf, values)
	if len(missing) > 0 {
		return RoleFiles{}, fmt.Errorf("routing secrets missing: %v", missing)
	}
	out.FRRConf = conf
	return out, nil
}
