package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/provision"
)

// The 5G SUCI home-network keys (provision/suci.go). Every change edits
// the core plan's draft; POST /core/preview and /core/deploy make it live.
// No operation returns a private key.

// suciManager is the provisioner's SUCI side.
type suciManager interface {
	SUCI(ctx context.Context) (*provision.SUCIState, error)
	GenerateSUCIKey(ctx context.Context, scheme, id int, label string) (*provision.SUCIState, int, error)
	ImportSUCIKey(ctx context.Context, scheme, id int, label, private string) (*provision.SUCIState, int, error)
	RetireSUCIKey(ctx context.Context, id int) (*provision.SUCIState, error)
	ReinstateSUCIKey(ctx context.Context, id int) (*provision.SUCIState, error)
	LabelSUCIKey(ctx context.Context, id int, label string) (*provision.SUCIState, error)
	DeleteSUCIKey(ctx context.Context, id int) (*provision.SUCIState, error)
	DiscardSUCI(ctx context.Context) (*provision.SUCIState, error)
	EnsureSUCIKeys(ctx context.Context) (*provision.SUCIState, error)
	SIMData(ctx context.Context, id int) (*provision.SUCISIMData, error)
}

// SUCIGenerateRequest asks for a new key.
type SUCIGenerateRequest struct {
	Scheme int    `json:"scheme" enum:"1,2" doc:"1: ECIES profile A (X25519); 2: ECIES profile B (secp256r1)"`
	ID     int    `json:"id,omitempty" required:"false" minimum:"0" maximum:"254" doc:"Key ID 1-254; 0 or absent: the lowest free ID. An ID in use is refused (keys are never replaced)"`
	Label  string `json:"label,omitempty" required:"false" maxLength:"80" doc:"Your note, e.g. the SIM batch it is for"`
}

// SUCIImportRequest brings in an existing private key.
type SUCIImportRequest struct {
	Scheme     int    `json:"scheme,omitempty" required:"false" enum:"0,1,2" doc:"1 profile A, 2 profile B; 0 or absent: the PEM key's curve decides (required for a raw hex key)"`
	ID         int    `json:"id,omitempty" required:"false" minimum:"0" maximum:"254" doc:"Key ID 1-254 (the ID the SIMs already carry); 0 or absent: the lowest free ID"`
	Label      string `json:"label,omitempty" required:"false" maxLength:"80" doc:"Your note"`
	PrivateKey string `json:"private_key" maxLength:"8192" doc:"Write-only: PEM (PRIVATE KEY or EC PRIVATE KEY, unencrypted) or the 32-byte key as 64 hex digits. Stored in the secret store, never returned"`
}

// SUCIKeyResult is the page after a key was added.
type SUCIKeyResult struct {
	KeyID int                  `json:"key_id" doc:"The new key's ID"`
	State *provision.SUCIState `json:"state"`
}

// SUCIRetireRequest confirms a retirement.
type SUCIRetireRequest struct {
	Acknowledge bool `json:"acknowledge" doc:"Must be true: once deployed, SIMs that still use the key can't register on 5G until reprogrammed"`
}

// SUCILabelRequest changes a key's note.
type SUCILabelRequest struct {
	Label string `json:"label" maxLength:"80" doc:"Your note (empty clears it)"`
}

type suciIDPath struct {
	ID int `path:"id" minimum:"1" maximum:"254" doc:"Key ID"`
}

func (s *Server) registerSUCI() {
	var m suciManager
	if s.d.Core != nil {
		m = s.d.Core
	}
	s.registerSUCIWith(m)
}

// suciErr maps the provisioner's refusals to HTTP errors.
func (s *Server) suciErr(err error) error {
	var se *provision.SUCIError
	if errors.As(err, &se) {
		return huma.NewError(se.Status, se.Msg)
	}
	return s.coreErr(err)
}

func (s *Server) registerSUCIWith(m suciManager) {
	tags := []string{"core"}
	type stateOut struct{ Body *provision.SUCIState }
	// write runs one draft edit: permission, the edit, its audit entry.
	write := func(ctx context.Context, action string, details map[string]any, fn func() (*provision.SUCIState, error)) (*stateOut, error) {
		if _, err := require(ctx, auth.PermSUCIKeys); err != nil {
			return nil, err
		}
		if m == nil {
			return nil, s.coreUnavailable()
		}
		st, err := fn()
		s.auditWrite(ctx, audit.Entry{Action: action, TargetType: "suci_key", TargetID: fmt.Sprint(details["id"]), Result: resultOf(err), Error: errText(err), Details: details})
		if err != nil {
			return nil, s.suciErr(err)
		}
		return &stateOut{Body: st}, nil
	}

	huma.Register(s.api, huma.Operation{OperationID: "getSUCI", Method: http.MethodGet, Path: "/core/suci",
		Summary: "The 5G SUCI home-network keys: the draft's keys with their public keys and status, what the live UDM loads, and the key new SIMs should carry",
		Description: "Public data only: private keys never leave the host. live.published_in_use is true while the UDM loads a published sample key " +
			"(anyone can de-conceal those SUCIs): deploy to replace it. sim_key is the newest key the deployed UDM loads.", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*stateOut, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			if m == nil {
				return nil, s.coreUnavailable()
			}
			st, err := m.SUCI(ctx)
			if err != nil {
				return nil, s.suciErr(err)
			}
			return &stateOut{Body: st}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "generateSUCIKey", Method: http.MethodPost, Path: "/core/suci/keys",
		Summary:     "Generate a SUCI home-network key into the core draft (rotation: a new ID; no key is ever replaced)",
		Description: "The private key goes to the secret store; deploy (POST /core/preview, /core/deploy) to write its file and load it in the UDM.", Tags: tags},
		func(ctx context.Context, in *struct{ Body SUCIGenerateRequest }) (*struct{ Body SUCIKeyResult }, error) {
			var id int
			out, err := write(ctx, "core.suci.generate", map[string]any{"id": in.Body.ID, "scheme": in.Body.Scheme, "label": in.Body.Label},
				func() (*provision.SUCIState, error) {
					st, got, err := m.GenerateSUCIKey(ctx, in.Body.Scheme, in.Body.ID, in.Body.Label)
					id = got
					return st, err
				})
			if err != nil {
				return nil, err
			}
			return &struct{ Body SUCIKeyResult }{Body: SUCIKeyResult{KeyID: id, State: out.Body}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "importSUCIKey", Method: http.MethodPost, Path: "/core/suci/keys/import",
		Summary:     "Import an existing SUCI home-network private key into the core draft (PEM or raw hex, checked against what the UDM loads)",
		Description: "For SIMs already programmed with a key made elsewhere. Published sample keys are refused. The key goes to the secret store and is never returned.", Tags: tags},
		func(ctx context.Context, in *struct{ Body SUCIImportRequest }) (*struct{ Body SUCIKeyResult }, error) {
			var id int
			out, err := write(ctx, "core.suci.import", map[string]any{"id": in.Body.ID, "scheme": in.Body.Scheme, "label": in.Body.Label},
				func() (*provision.SUCIState, error) {
					st, got, err := m.ImportSUCIKey(ctx, in.Body.Scheme, in.Body.ID, in.Body.Label, in.Body.PrivateKey)
					id = got
					return st, err
				})
			if err != nil {
				return nil, err
			}
			return &struct{ Body SUCIKeyResult }{Body: SUCIKeyResult{KeyID: id, State: out.Body}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "createDefaultSUCIKeys", Description: "Creates the two standard home-network keys (profile A as key 1, profile B as key 2) in the core draft when it has none. Idempotent: a plan that already has keys is left as it is. Deploy to load them into the UDM.", Method: http.MethodPost, Path: "/core/suci/keys/defaults",
		Summary: "Generate the first keys (profile A key 1, profile B key 2) when the plan has none; a plan with keys is left as it is", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*stateOut, error) {
			return write(ctx, "core.suci.defaults", map[string]any{"id": "1,2"}, func() (*provision.SUCIState, error) { return m.EnsureSUCIKeys(ctx) })
		})

	huma.Register(s.api, huma.Operation{OperationID: "updateSUCIKey", Description: "Changes only the label of a SUCI key in the core draft (the key material never changes; rotate by adding a key).", Method: http.MethodPut, Path: "/core/suci/keys/{id}",
		Summary: "Change a SUCI key's label in the core draft", Tags: tags},
		func(ctx context.Context, in *struct {
			ID   int `path:"id" minimum:"1" maximum:"254" doc:"Key ID"`
			Body SUCILabelRequest
		}) (*stateOut, error) {
			return write(ctx, "core.suci.label", map[string]any{"id": in.ID, "label": in.Body.Label},
				func() (*provision.SUCIState, error) { return m.LabelSUCIKey(ctx, in.ID, in.Body.Label) })
		})

	huma.Register(s.api, huma.Operation{OperationID: "retireSUCIKey", Method: http.MethodPost, Path: "/core/suci/keys/{id}/retire",
		Summary: "Retire a SUCI key in the core draft: once deployed the UDM stops loading it (its private key is kept; reinstate undoes it)",
		Description: "SIMs that still conceal with this key can't register on 5G until they are reprogrammed with another key. The last key the UDM loads " +
			"can't be retired: generate its replacement first. acknowledge must be true.", Tags: tags},
		func(ctx context.Context, in *struct {
			ID   int `path:"id" minimum:"1" maximum:"254" doc:"Key ID"`
			Body SUCIRetireRequest
		}) (*stateOut, error) {
			if !in.Body.Acknowledge {
				return nil, huma.Error422UnprocessableEntity(fmt.Sprintf("Retiring key %d stops SIMs that use it from registering on 5G: send acknowledge: true.", in.ID))
			}
			return write(ctx, "core.suci.retire", map[string]any{"id": in.ID},
				func() (*provision.SUCIState, error) { return m.RetireSUCIKey(ctx, in.ID) })
		})

	huma.Register(s.api, huma.Operation{OperationID: "reinstateSUCIKey", Description: "Puts a retired SUCI key back into the core draft so the UDM loads it again on the next deployment. 409 when its private key is no longer stored.", Method: http.MethodPost, Path: "/core/suci/keys/{id}/reinstate",
		Summary: "Load a retired SUCI key again (core draft; its private key must still be stored)", Tags: tags},
		func(ctx context.Context, in *suciIDPath) (*stateOut, error) {
			return write(ctx, "core.suci.reinstate", map[string]any{"id": in.ID},
				func() (*provision.SUCIState, error) { return m.ReinstateSUCIKey(ctx, in.ID) })
		})

	huma.Register(s.api, huma.Operation{OperationID: "deleteSUCIKey", Method: http.MethodDelete, Path: "/core/suci/keys/{id}",
		Summary: "Delete a retired SUCI key from the core draft; the next deployment deletes its file and stored private key for good",
		Description: "Only a retired key, and only once its retirement is deployed (the UDM no longer loads it). A key that was never deployed is deleted at once. " +
			"There is no undo: SIMs programmed with it can never use it again.", Tags: tags},
		func(ctx context.Context, in *suciIDPath) (*stateOut, error) {
			return write(ctx, "core.suci.delete", map[string]any{"id": in.ID},
				func() (*provision.SUCIState, error) { return m.DeleteSUCIKey(ctx, in.ID) })
		})

	huma.Register(s.api, huma.Operation{OperationID: "discardSUCI", Description: "Throws away undeployed SUCI key changes: the draft gets the deployed keys back, and keys that were never deployed are deleted from the secret store.", Method: http.MethodPost, Path: "/core/suci/discard",
		Summary: "Put the deployed keys back in the core draft (keys never deployed are deleted)", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*stateOut, error) {
			return write(ctx, "core.suci.discard", map[string]any{"id": "*"}, func() (*provision.SUCIState, error) { return m.DiscardSUCI(ctx) })
		})

	simData := func(ctx context.Context, id int) (*struct{ Body *provision.SUCISIMData }, error) {
		if _, err := require(ctx, auth.PermConfigRead); err != nil {
			return nil, err
		}
		if m == nil {
			return nil, s.coreUnavailable()
		}
		d, err := m.SIMData(ctx, id)
		if err != nil {
			return nil, s.suciErr(err)
		}
		return &struct{ Body *provision.SUCISIMData }{Body: d}, nil
	}
	huma.Register(s.api, huma.Operation{OperationID: "getSUCIKeySIMData", Method: http.MethodGet, Path: "/core/suci/keys/{id}/sim-data",
		Summary:     "What to program into SIMs for one key: protection scheme and key ID, the public key, EF.SUCI_Calc_Info (pySim JSON and hex), the routing indicator and the UERANSIM fields",
		Description: "Public data only. warnings say why a SIM shouldn't carry the key yet (not deployed, retired).", Tags: tags},
		func(ctx context.Context, in *suciIDPath) (*struct{ Body *provision.SUCISIMData }, error) {
			return simData(ctx, in.ID)
		})
	huma.Register(s.api, huma.Operation{OperationID: "getSUCISIMData", Description: "What to program into SIMs: for every key the deployed UDM loads (newest first), the home-network public key, its identifier and protection scheme, plus EF.SUCI_Calc_Info encoding all of them.", Method: http.MethodGet, Path: "/core/suci/sim-data",
		Summary: "What to program into SIMs for every key the deployed UDM loads, newest first (EF.SUCI_Calc_Info with all of them)", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *provision.SUCISIMData }, error) {
			return simData(ctx, 0)
		})
}
