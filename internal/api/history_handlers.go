package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/paulmataruso/easyopen5gs/internal/audit"
	"github.com/paulmataruso/easyopen5gs/internal/auth"
	"github.com/paulmataruso/easyopen5gs/internal/logs"
	"github.com/paulmataruso/easyopen5gs/internal/network"
	"github.com/paulmataruso/easyopen5gs/internal/settingsver"
)

type historyKindPath struct {
	Kind string `path:"kind" enum:"core,network,logship,auth"`
}

type historyVersionPath struct {
	Kind string `path:"kind" enum:"core,network,logship,auth"`
	ID   uint64 `path:"id"`
}

func (s *Server) historyErr(err error) error {
	var se huma.StatusError
	switch {
	case errors.As(err, &se):
		return err
	case errors.Is(err, settingsver.ErrNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, errHistoryStale),
		errors.Is(err, network.ErrOtherChangePending), errors.Is(err, network.ErrWarnings), errors.Is(err, network.ErrNoChange):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, network.ErrProblems):
		return huma.Error422UnprocessableEntity(err.Error())
	case errors.Is(err, auth.ErrNoFactor):
		return huma.Error409Conflict(err.Error())
	}
	var inv *logs.InvalidError
	if errors.As(err, &inv) || errors.Is(err, logs.ErrDuplicateName) || errors.Is(err, logs.ErrNotFound) || errors.Is(err, logs.ErrRunning) {
		return s.logsErr(err)
	}
	// The core provisioner (CoreSites) returns huma status errors for its
	// own 404/409 cases; anything else is a server error.
	return err
}

func (s *Server) registerHistory() {
	tags := []string{"history"}

	// Each confirmed network model is a version of the network's history.
	if s.d.Network != nil {
		s.d.Network.SetHistory(func(ctx context.Context, before *network.Model, after network.Model, rollbackOf uint64, actor audit.Actor, summary string) {
			source := settingsver.SourceApply
			if rollbackOf != 0 {
				source = settingsver.SourceRollback
			}
			var b any
			if before != nil {
				b = *before
			}
			s.recordSetting(ctx, histNetwork, b, after, source, actor, summary)
		})
	}

	huma.Register(s.api, huma.Operation{OperationID: "listHistory", Method: http.MethodGet, Path: "/history/{kind}",
		Summary: "Version history of a group of settings, newest first",
		Description: "core: the deployed core configuration (every deployment and rollback); network: each confirmed network model; " +
			"logship, auth: each saved value. Reading needs the permission of the page showing the settings.",
		Tags: tags},
		func(ctx context.Context, in *historyKindPath) (*struct{ Body HistoryList }, error) {
			p, err := historyRead(ctx, in.Kind)
			if err != nil {
				return nil, err
			}
			vs, err := s.historyList(ctx, in.Kind)
			if err != nil {
				return nil, s.historyErr(err)
			}
			return &struct{ Body HistoryList }{Body: HistoryList{Kind: in.Kind, Title: historyTitles[in.Kind], Versions: vs,
				CanRollback: historyCan(p, in.Kind), Confirm: in.Kind == histNetwork}}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getHistoryVersion", Method: http.MethodGet, Path: "/history/{kind}/versions/{id}",
		Summary: "A version's settings (secrets redacted), the version before it and the settings in force", Tags: tags},
		func(ctx context.Context, in *historyVersionPath) (*struct{ Body HistoryDetail }, error) {
			if _, err := historyRead(ctx, in.Kind); err != nil {
				return nil, err
			}
			d, err := s.historyDetail(ctx, in.Kind, in.ID)
			if err != nil {
				return nil, s.historyErr(err)
			}
			return &struct{ Body HistoryDetail }{Body: *d}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "previewHistoryRollback", Method: http.MethodPost, Path: "/history/{kind}/versions/{id}/preview",
		Summary: "What rolling back to a version would do, checked as saving it would be; nothing is changed", Tags: tags},
		func(ctx context.Context, in *historyVersionPath) (*struct{ Body HistoryPreview }, error) {
			if _, err := historyWrite(ctx, in.Kind); err != nil {
				return nil, err
			}
			pv, err := s.historyPreview(ctx, in.Kind, in.ID)
			if err != nil {
				return nil, s.historyErr(err)
			}
			return &struct{ Body HistoryPreview }{Body: *pv}, nil
		})

	type rollbackIn struct {
		Kind string `path:"kind" enum:"core,network,logship,auth"`
		ID   uint64 `path:"id"`
		Body HistoryRollbackRequest
	}
	huma.Register(s.api, huma.Operation{OperationID: "rollbackHistory", Method: http.MethodPost, Path: "/history/{kind}/versions/{id}/rollback",
		Summary: "Roll back to a version",
		Description: "Checked again exactly as previewed (pass the preview's expect). The core configuration and the network roll back as a change " +
			"that is reverted unless confirmed before its deadline (confirm it like any service-address or network change); the other settings are saved at once and recorded as a new version.",
		Tags: tags},
		func(ctx context.Context, in *rollbackIn) (*struct{ Body HistoryRollbackResult }, error) {
			p, err := historyWrite(ctx, in.Kind)
			if err != nil {
				return nil, err
			}
			res, err := s.historyRollback(ctx, in.Kind, in.ID, in.Body, p)
			if err != nil {
				return nil, s.historyErr(err)
			}
			return &struct{ Body HistoryRollbackResult }{Body: *res}, nil
		})
}
