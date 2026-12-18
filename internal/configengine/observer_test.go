package configengine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeObserver struct {
	changed []string // path: content seen by FileChanged
}

func (f *fakeObserver) FileNotes(_ context.Context, _, path, content string) []FileNote {
	switch {
	case strings.Contains(content, "BADCPU"):
		return []FileNote{{Path: path, Severity: "error", Message: "CPU 99 does not exist"}}
	case strings.Contains(content, "NOTE"):
		return []FileNote{{Path: path, Severity: "warning", Message: "ignored", FixLabel: "Remove", FixContent: "fixed\n"}}
	}
	return nil
}

func (f *fakeObserver) FileChanged(_ context.Context, _, path, content string) {
	f.changed = append(f.changed, path+": "+content)
}

// The core plan's rules reach a review as notes; an error blocks the apply;
// an applied file is reported to the observer.
func TestObserverNotesAndFollow(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	obs := &fakeObserver{}
	r.e.SetObserver(obs)
	r.apply(t, map[string]string{r.main: "a: 1\n"}, "initial")
	obs.changed = nil

	if err := r.e.PutDraftFile(ctx, r.comp, r.main, "a: BADCPU\n", 0); err != nil {
		t.Fatal(err)
	}
	rev, err := r.e.Review(ctx, r.comp, nil)
	if err != nil || len(rev.Notes) != 1 || rev.Notes[0].Severity != "error" {
		t.Fatalf("review: %v %+v", err, rev)
	}
	if _, err := r.e.Apply(ctx, ApplyRequest{Component: r.comp}); !errors.Is(err, ErrValidation) {
		t.Fatalf("an error note must block the apply: %v", err)
	}
	if len(obs.changed) != 0 {
		t.Error("the observer saw a file that was not written")
	}

	if err := r.e.PutDraftFile(ctx, r.comp, r.main, "a: NOTE\n", 0); err != nil {
		t.Fatal(err)
	}
	rev, err = r.e.Review(ctx, r.comp, nil)
	if err != nil || len(rev.Notes) != 1 || rev.Notes[0].FixContent != "fixed\n" {
		t.Fatalf("review: %v %+v", err, rev)
	}
	id, err := r.e.Apply(ctx, ApplyRequest{Component: r.comp})
	if err != nil {
		t.Fatal(err)
	}
	r.wait(t, id)
	if len(obs.changed) != 1 || obs.changed[0] != r.main+": a: NOTE\n" {
		t.Errorf("observer saw %v", obs.changed)
	}
}

// A hand edit detected by the watcher is reported to the observer too.
func TestObserverSeesExternalEdit(t *testing.T) {
	r := newRollbackEnv(t)
	ctx := context.Background()
	obs := &fakeObserver{}
	r.e.SetObserver(obs)
	r.apply(t, map[string]string{r.main: "a: 1\n"}, "initial")
	obs.changed = nil
	r.agent.set(r.main, "a: 2\n")
	c, _ := r.e.Component(r.comp)
	if err := r.e.recordIfChanged(ctx, c, r.main, sha("a: 2\n")); err != nil {
		t.Fatal(err)
	}
	if len(obs.changed) != 1 || obs.changed[0] != r.main+": a: 2\n" {
		t.Errorf("observer saw %v", obs.changed)
	}
}
