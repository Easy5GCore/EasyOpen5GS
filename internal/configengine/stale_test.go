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
	// The draft follows the live file on its own: its edits are merged
	// onto the new rendering and the file says so.
	if stale() {
		t.Fatal("the draft is still stale after the core deployment: it should have been merged")
	}
	fc, _ := r.e.File(ctx, r.comp, r.main)
	if fc.Draft == nil || !strings.Contains(*fc.Draft, "n3.upf.example") || !strings.Contains(*fc.Draft, "level: debug") || !fc.DraftMerged {
		t.Errorf("merged draft (merged=%v):\n%v", fc.DraftMerged, fc.Draft)
	}
	ods, err := r.e.OpenDrafts(ctx)
	if err != nil || len(ods) == 0 || ods[0].Files[0].Stale {
		t.Fatalf("open drafts: %v %+v", err, ods)
	}

	// Another deployment changes the line the draft changed: a conflict,
	// and the draft is left as it was.
	before := *fc.Draft
	deploy(strings.Replace(v2, "level: info", "level: warning", 1))
	if !stale() {
		t.Fatal("a conflicting change must leave the draft stale")
	}
	res, err := r.e.RebaseDraft(ctx, r.comp, r.main, 0)
	if !errors.Is(err, ErrRebase) || res == nil || res.Applied || res.Files[0].Result != RebaseConflict || len(res.Files[0].Conflicts) == 0 {
		t.Fatalf("conflicting rebase: %v %+v", err, res)
	}
	if fc, _ := r.e.File(ctx, r.comp, r.main); fc.Draft == nil || *fc.Draft != before || !fc.DraftStale {
		t.Error("a conflicting rebase changed the draft or cleared its stale mark")
	}

	// The live file catches up with the draft: the draft of it is dropped.
	deploy(before)
	if fc, _ := r.e.File(ctx, r.comp, r.main); fc.Draft != nil {
		t.Error("the draft still holds a file the live one already matches")
	}
}

const sgwuBase = "sgwu:\n  gtpu:\n    backend: native\n    workers: 2\n    cpu_affinity: [2, 3]\n  metrics:\n    port: 9090\n"

// The owner's case: a hand edit of workers and cpu_affinity, a draft edit
// of backend. The draft follows the hand edit; applying keeps it.
func TestDraftFollowsHandEdit(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	r.apply(t, map[string]string{r.main: sgwuBase}, "initial")
	if err := r.e.PutDraftFile(ctx, r.comp, r.main, strings.Replace(sgwuBase, "backend: native", "backend: socket", 1), 0); err != nil {
		t.Fatal(err)
	}
	live := strings.Replace(strings.Replace(sgwuBase, "workers: 2", "workers: 4", 1), "[2, 3]", "[8, 9, 10, 11]", 1)
	r.agent.set(r.main, live)
	want := "sgwu:\n  gtpu:\n    backend: socket\n    workers: 4\n    cpu_affinity: [8, 9, 10, 11]\n  metrics:\n    port: 9090\n"

	d, err := r.e.GetDraft(ctx, r.comp)
	if err != nil || d.Files[r.main].Content != want || !d.Files[r.main].Merged {
		t.Fatalf("draft: %v %+v", err, d)
	}
	rev, err := r.e.Review(ctx, r.comp, nil)
	if err != nil || rev.Conflicts || len(rev.Files) != 1 || !rev.Files[0].Merged || rev.Files[0].Modified != want {
		t.Fatalf("review: %v %+v", err, rev)
	}
	id, err := r.e.Apply(ctx, ApplyRequest{Component: r.comp})
	if err != nil {
		t.Fatal(err)
	}
	r.wait(t, id)
	if got := r.agent.get(r.main); got != want {
		t.Errorf("live after apply:\n%s", got)
	}
}

// A real conflict is answered per place; the hand edit is the default
// answer to pick and nothing is applied before every place has one.
func TestDraftConflictNeedsAnswers(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	r.apply(t, map[string]string{r.main: sgwuBase}, "initial")
	draft := strings.Replace(strings.Replace(sgwuBase, "workers: 2", "workers: 3", 1), "port: 9090", "port: 9191", 1)
	if err := r.e.PutDraftFile(ctx, r.comp, r.main, draft, 0); err != nil {
		t.Fatal(err)
	}
	r.agent.set(r.main, strings.Replace(strings.Replace(sgwuBase, "workers: 2", "workers: 4", 1), "port: 9090", "port: 9292", 1))

	rev, err := r.e.Review(ctx, r.comp, nil)
	if err != nil || !rev.Conflicts || len(rev.Files[0].Conflicts) != 2 {
		t.Fatalf("review: %v %+v", err, rev)
	}
	c0 := rev.Files[0].Conflicts[0]
	if !strings.Contains(c0.Mine, "workers: 3") || !strings.Contains(c0.Live, "workers: 4") {
		t.Errorf("conflict: %+v", c0)
	}
	if _, err := r.e.Apply(ctx, ApplyRequest{Component: r.comp}); !errors.Is(err, ErrConflict) {
		t.Fatalf("apply without answers: %v", err)
	}
	// One answer of two is not enough.
	if _, err := r.e.Apply(ctx, ApplyRequest{Component: r.comp, Resolutions: Resolutions{r.main: {ResolveLive, ""}}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("apply with one answer: %v", err)
	}
	if _, err := r.e.Review(ctx, r.comp, Resolutions{r.main: {"bogus", ""}}); err == nil {
		t.Error("an unknown answer was accepted")
	}
	// Review with answers shows the result without saving it.
	rev, err = r.e.Review(ctx, r.comp, Resolutions{r.main: {ResolveLive, ResolveMine}})
	if err != nil || rev.Conflicts || !strings.Contains(rev.Files[0].Modified, "workers: 4") || !strings.Contains(rev.Files[0].Modified, "port: 9191") {
		t.Fatalf("answered review: %v %+v", err, rev)
	}
	if a := rev.Files[0].Conflicts; len(a) != 2 || a[0].Answer != ResolveLive || a[1].Answer != ResolveMine {
		t.Errorf("answered conflicts are listed with their answers: %+v", a)
	}
	if fc, _ := r.e.File(ctx, r.comp, r.main); !fc.DraftStale {
		t.Error("a review saved the answers")
	}
	id, err := r.e.Apply(ctx, ApplyRequest{Component: r.comp, Resolutions: Resolutions{r.main: {ResolveLive, ResolveMine}}})
	if err != nil {
		t.Fatal(err)
	}
	r.wait(t, id)
	want := strings.Replace(strings.Replace(sgwuBase, "workers: 2", "workers: 4", 1), "port: 9090", "port: 9191", 1)
	if got := r.agent.get(r.main); got != want {
		t.Errorf("live after apply:\n%s", got)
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

// A draft that creates a file (a new conf.d file) lists it with the
// component's files: the draft's file count and the file tree include it.
func TestFilesListsDraftCreatedFiles(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	r.apply(t, map[string]string{r.main: "a: 1\n"}, "initial")
	if err := r.e.PutDraftFile(ctx, r.comp, r.extra, "b: 2\n", 0); err != nil {
		t.Fatal(err)
	}
	fs, err := r.e.Files(ctx, r.comp)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		if f.InDraft {
			got = append(got, f.Path)
			if f.Path == r.extra && f.Exists {
				t.Errorf("%s: listed as existing", f.Path)
			}
		}
	}
	if len(got) != 1 || got[0] != r.extra {
		t.Fatalf("in draft: %q, want the new file %s", got, r.extra)
	}
}
