package configengine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// A core deployment rewrites a file that has an open component draft: the
// draft is marked stale (on the file list, the file view and the open-draft
// list) and can be rebased onto the new live file, or it conflicts.
func TestStaleDraftRebase(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	v1 := "upf:\n  pfcp:\n    server:\n      - address: upf.example\n  gtpu:\n    server:\n      - address: 192.0.2.1\nlogger:\n  level: info\n"
	r.apply(t, map[string]string{r.main: v1}, "initial")

	// The admin starts a draft: a logger change.
	draft := strings.Replace(v1, "level: info", "level: debug", 1)
	if err := r.e.PutDraftFile(ctx, r.comp, r.main, draft, 0); err != nil {
		t.Fatal(err)
	}
	stale := func() bool {
		t.Helper()
		fs, err := r.e.Files(ctx, r.comp)
		if err != nil {
			t.Fatal(err)
		}
		fc, err := r.e.File(ctx, r.comp, r.main)
		if err != nil {
			t.Fatal(err)
		}
		var listed bool
		for _, f := range fs {
			if f.Path == r.main {
				listed = f.DraftStale
			}
		}
		if listed != fc.DraftStale {
			t.Errorf("file list says stale=%v, file view %v", listed, fc.DraftStale)
		}
		return fc.DraftStale
	}
	if stale() {
		t.Fatal("a fresh draft is stale")
	}

	// A core deployment renders the file again (FQDN instead of the IP)
	// and records it, as provision does.
	v2 := strings.Replace(v1, "192.0.2.1", "n3.upf.example", 1)
	deploy := func(content string) {
		t.Helper()
		r.agent.set(r.main, content)
		if err := r.e.RecordWrite(ctx, r.comp, r.main, content, sha(content), SourceBase, "core", 0, "core deployment"); err != nil {
			t.Fatal(err)
		}
	}
	deploy(v2)
	if !stale() {
		t.Fatal("the draft is not marked stale after the core deployment")
	}
	ods, err := r.e.OpenDrafts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, d := range ods {
		if d.Component == r.comp {
			found = len(d.Files) == 1 && d.Files[0].Stale
		}
	}
	if !found {
		t.Errorf("open drafts: %+v", ods)
	}

	// Rebase: the draft keeps its logger change on top of the new rendering.
	res, err := r.e.RebaseDraft(ctx, r.comp, "", 0)
	if err != nil || !res.Applied || res.Files[0].Result != RebaseRebased {
		t.Fatalf("rebase: %v %+v", err, res)
	}
	fc, _ := r.e.File(ctx, r.comp, r.main)
	if fc.Draft == nil || !strings.Contains(*fc.Draft, "n3.upf.example") || !strings.Contains(*fc.Draft, "level: debug") {
		t.Errorf("rebased draft:\n%v", fc.Draft)
	}
	if stale() {
		t.Error("still stale after the rebase")
	}

	// Another deployment changes the line the draft changed: conflict, and
	// the draft is left as it was.
	before := *fc.Draft
	deploy(strings.Replace(v2, "level: info", "level: warning", 1))
	res, err = r.e.RebaseDraft(ctx, r.comp, r.main, 0)
	if !errors.Is(err, ErrRebase) || res == nil || res.Applied || res.Files[0].Result != RebaseConflict || len(res.Files[0].Conflicts) == 0 {
		t.Fatalf("conflicting rebase: %v %+v", err, res)
	}
	if fc, _ := r.e.File(ctx, r.comp, r.main); fc.Draft == nil || *fc.Draft != before || !fc.DraftStale {
		t.Error("a conflicting rebase changed the draft or cleared its stale mark")
	}

	// The live file catches up with the draft: rebasing drops the file.
	deploy(before)
	if !stale() {
		t.Fatal("not stale")
	}
	if fc, _ := r.e.File(ctx, r.comp, r.main); fc.Draft == nil {
		t.Fatal("draft gone early")
	}
	// The draft's base is the "warning" version now gone from disk: merge
	// against it gives the live file itself.
	res, err = r.e.RebaseDraft(ctx, r.comp, "", 0)
	if err != nil || !res.Applied || res.Files[0].Result != RebaseDropped {
		t.Fatalf("catch-up rebase: %v %+v", err, res)
	}
	if fc, _ := r.e.File(ctx, r.comp, r.main); fc.Draft != nil {
		t.Error("the draft still holds a file the live one already matches")
	}
}

// A draft whose base version is not in the history can't be rebased.
func TestStaleDraftWithoutBase(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	r.apply(t, map[string]string{r.main: "a: 1\n"}, "initial")
	if err := r.e.PutDraftFile(ctx, r.comp, r.main, "a: 2\n", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.db.ExecContext(ctx, `DELETE FROM config_revisions WHERE component = ?`, r.comp); err != nil {
		t.Fatal(err)
	}
	r.agent.set(r.main, "a: 1\nb: 1\n")
	res, err := r.e.RebaseDraft(ctx, r.comp, "", 0)
	if !errors.Is(err, ErrRebase) || res.Files[0].Result != RebaseNoBase {
		t.Fatalf("%v %+v", err, res)
	}
}
