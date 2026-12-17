package api

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/paulmataruso/easyopen5gs/internal/audit"
)

// fakeCoreSites is a CoreSites with two deployed versions.
type fakeCoreSites struct {
	rolledBack uint64
	actor      audit.Actor
}

func (f *fakeCoreSites) Versions(context.Context, int) ([]HistoryVersion, error) {
	now := time.Now()
	return []HistoryVersion{
		{ID: 2, Created: now, Source: "core_deploy", ActorName: "alice", Summary: "N3 moved", JobID: 12, Current: true},
		{ID: 1, Created: now.Add(-time.Hour), Source: "core_deploy", ActorName: "alice", Summary: "first deploy", JobID: 11},
	}, nil
}

func (f *fakeCoreSites) Version(_ context.Context, id uint64) (any, error) {
	if id > 2 || id == 0 {
		return nil, huma.Error404NotFound("no such version")
	}
	return map[string]any{"version": id, "mcc": "001"}, nil
}

func (f *fakeCoreSites) Live(context.Context) (any, error) {
	return map[string]any{"version": 2, "mcc": "001"}, nil
}

func (f *fakeCoreSites) PreviewRollback(_ context.Context, id uint64, pv *HistoryPreview) error {
	pv.Version = HistoryVersion{ID: id}
	pv.Changes = append(pv.Changes, "version: 2 → 1")
	pv.Expect = "e1"
	return nil
}

func (f *fakeCoreSites) Rollback(_ context.Context, id uint64, in HistoryRollbackRequest, actor audit.Actor) (uint64, error) {
	if in.Expect != "e1" {
		return 0, errHistoryStale
	}
	f.rolledBack, f.actor = id, actor
	return 99, nil
}

// The core history goes through the provisioner's hook; without one it is
// empty.
func TestCoreHistoryHook(t *testing.T) {
	ctx := context.Background()
	s := &Server{d: Deps{Log: slog.New(slog.DiscardHandler)}}
	if vs, err := s.historyList(ctx, histCore); err != nil || len(vs) != 0 {
		t.Fatalf("no provisioner: %v %v", vs, err)
	}
	if _, err := s.historyPreview(ctx, histCore, 1); err == nil {
		t.Fatal("no provisioner: preview found a version")
	}

	f := &fakeCoreSites{}
	s.d.CoreSites = f
	vs, err := s.historyList(ctx, histCore)
	if err != nil || len(vs) != 2 || !vs[0].Current || vs[1].JobID != 11 {
		t.Fatalf("versions: %+v %v", vs, err)
	}
	det, err := s.historyDetail(ctx, histCore, 1)
	if err != nil || det.Previous != "" || det.Value == "" || det.Current == "" {
		t.Fatalf("detail: %+v %v", det, err)
	}
	pv, err := s.historyPreview(ctx, histCore, 1)
	if err != nil || pv.Expect != "e1" || len(pv.Changes) != 1 {
		t.Fatalf("preview: %+v %v", pv, err)
	}
	if _, err := s.historyRollback(ctx, histCore, 1, HistoryRollbackRequest{Expect: "old"}, nil); !errors.Is(err, errHistoryStale) {
		t.Fatalf("stale rollback: %v", err)
	}
	res, err := s.historyRollback(ctx, histCore, 1, HistoryRollbackRequest{Expect: "e1"}, nil)
	if err != nil || res.Status != "pending" || res.JobID != 99 || f.rolledBack != 1 {
		t.Fatalf("rollback: %+v %v", res, err)
	}
}
