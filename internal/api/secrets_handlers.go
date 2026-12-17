package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/configengine"
)

// SecretRotation is the outcome of a rotation: a deployment job.
type SecretRotation struct {
	JobID   uint64 `json:"job_id,omitempty" required:"false"`
	Message string `json:"message"`
}

// HistoryScrubState is the last history scrub and the current rules.
type HistoryScrubState struct {
	RulesVersion int                       `json:"rules_version"`
	Last         *configengine.ScrubReport `json:"last,omitempty" required:"false"`
}

// RotatableSecret is a secret EasyOpen5GS generates for the deployed core,
// with what rotating it touches.
type RotatableSecret struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Kind is "deploy": a redeployment writes the new value.
	Kind string `json:"kind" enum:"deploy"`
	// Copies are other names holding the same value (they follow it).
	Copies []string `json:"copies"`
	// Files are the files that hold the secret or a copy.
	Files []string `json:"files"`
	// Units are the services that may be restarted or reloaded.
	Units []string `json:"units"`
	// Impact explains what a restart of each affected component interrupts.
	Impact []string `json:"impact"`
}

// ErrNotRotatable means a secret is not one the deployed core generates.
var ErrNotRotatable = errors.New("not a secret EasyOpen5GS generates for the deployed core")

// SecretRotator lists and rotates the secrets the deployed core uses.
//
// The deployed core generates no secrets (the OSPF MD5 key is entered in
// the setup wizard and rotated by entering a new one), so Deps.Rotator is
// nil and the list is empty.
type SecretRotator interface {
	RotatableSecrets(ctx context.Context) ([]RotatableSecret, error)
	// RotateSecret redeploys the core with a new random value and returns
	// the job (ErrNotRotatable for other names).
	RotateSecret(ctx context.Context, name string, actor audit.Actor) (jobID uint64, err error)
}

func (s *Server) registerSecrets() {
	tags := []string{"system"}

	huma.Register(s.api, huma.Operation{OperationID: "listRotatableSecrets", Method: http.MethodGet, Path: "/secrets/rotatable",
		Summary: "Secrets EasyOpen5GS generates for the deployed core, with the files and services rotating each one touches", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body []RotatableSecret }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			list := []RotatableSecret{}
			if s.d.Rotator != nil {
				l, err := s.d.Rotator.RotatableSecrets(ctx)
				if err != nil {
					return nil, s.internal(err)
				}
				list = append(list, l...)
			}
			return &struct{ Body []RotatableSecret }{Body: list}, nil
		})

	type rotateInput struct {
		Name string `path:"name" pattern:"^[A-Za-z0-9_.\\-]+$" maxLength:"128"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "rotateSecret", Method: http.MethodPost, Path: "/secrets/{name}/rotate",
		Summary: "Give a generated secret a new random value: the core in force is deployed again, which rewrites the files that hold it and restarts only the services whose files changed",
		Tags:    tags, DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *rotateInput) (*struct{ Body SecretRotation }, error) {
			if _, err := require(ctx, auth.PermConfigAdvanced); err != nil {
				return nil, err
			}
			if _, err := require(ctx, auth.PermConfigWrite); err != nil {
				return nil, err
			}
			fail := func(err error) {
				s.auditWrite(ctx, audit.Entry{Action: "secret.rotate", TargetType: "secret", TargetID: in.Name, Result: audit.ResultFailure, Error: err.Error()})
			}
			if s.d.Rotator == nil {
				err := ErrNotRotatable
				fail(err)
				return nil, huma.Error422UnprocessableEntity(in.Name + ": " + err.Error() + "; change it with Change instead")
			}
			id, err := s.d.Rotator.RotateSecret(ctx, in.Name, actorOf(ctx))
			if err != nil {
				fail(err)
				if errors.Is(err, ErrNotRotatable) {
					return nil, huma.Error422UnprocessableEntity(in.Name + ": " + err.Error() + "; change it with Change instead")
				}
				var se huma.StatusError
				if errors.As(err, &se) {
					return nil, err
				}
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "secret.rotate", TargetType: "secret", TargetID: in.Name, Result: audit.ResultSuccess,
				Details: map[string]any{"kind": "deploy", "job_id": id}})
			return &struct{ Body SecretRotation }{Body: SecretRotation{JobID: id, Message: "Deploying with a new value"}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getHistoryScrub", Method: http.MethodGet, Path: "/secrets/history-scrub",
		Summary: "The last re-masking of secret values stored in the configuration history and job logs (counts only)", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body HistoryScrubState }, error) {
			if _, err := require(ctx, auth.PermConfigRead); err != nil {
				return nil, err
			}
			last, err := s.d.Config2.ScrubStatus(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body HistoryScrubState }{Body: HistoryScrubState{RulesVersion: configengine.MaskRulesVersion, Last: last}}, nil
		})

	type scrubInput struct {
		Body struct {
			DryRun bool `json:"dry_run,omitempty" required:"false" doc:"Count only; change nothing"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "runHistoryScrub", Method: http.MethodPost, Path: "/secrets/history-scrub",
		Summary: "Re-mask secret values stored in the configuration history, deployed versions, drafts and job logs with the current rules (runs by itself at startup when the rules change)",
		Tags:    tags},
		func(ctx context.Context, in *scrubInput) (*struct{ Body configengine.ScrubReport }, error) {
			if _, err := require(ctx, auth.PermConfigAdvanced); err != nil {
				return nil, err
			}
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
			defer cancel()
			rep, err := s.d.Config2.ScrubHistory(sctx, in.Body.DryRun, "manual", actorOf(ctx))
			if err != nil {
				return nil, s.internal(fmt.Errorf("history scrub: %w", err))
			}
			return &struct{ Body configengine.ScrubReport }{Body: *rep}, nil
		})
}
