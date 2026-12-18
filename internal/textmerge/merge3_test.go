package textmerge

import (
	"strings"
	"testing"
)

func TestMerge3(t *testing.T) {
	base := "a\nb\nc\nd\n"
	tests := []struct {
		name         string
		base         string
		ours, theirs string
		want         string
		conflicts    int
	}{
		{"separate edits", base, "a\nB\nc\nd\n", "a\nb\nc\nD\n", "a\nB\nc\nD\n", 0},
		{"adjacent edits of different lines", base, "a\nB\nc\nd\n", "a\nb\nC\nd\n", "a\nB\nC\nd\n", 0},
		{"same line differently", base, "a\nB\nc\nd\n", "a\nX\nc\nd\n", "a\nB\nc\nd\n", 1},
		{"same edit", base, "a\nB\nc\nd\n", "a\nB\nc\nd\n", "a\nB\nc\nd\n", 0},
		{"one of two lines clashes", base, "a\nB\nC\nd\n", "a\nX\nc\nd\n", "a\nB\nC\nd\n", 1},
		{"both lines clash", base, "a\nB\nC\nd\n", "a\nX\nY\nd\n", "a\nB\nC\nd\n", 2},
		{"insertion next to an edit stays a conflict", base, "a\nb\nNEW\nc\nd\n", "a\nB\nc\nd\n", "a\nb\nNEW\nc\nd\n", 1},
		{"unequal lengths stay one conflict", base, "a\nB\nC\nd\n", "a\nX\nd\n", "a\nB\nC\nd\n", 1},
		{"deletion against an edit", base, "a\nc\nd\n", "a\nB\nc\nd\n", "a\nc\nd\n", 1},
		{"identical edits on neighbours", base, "a\nB\nC\nd\n", "a\nB\nc\nd\n", "a\nB\nC\nd\n", 0},
	}
	for _, tc := range tests {
		got, conf := Merge3(tc.base, tc.ours, tc.theirs)
		if len(conf) != tc.conflicts || got != tc.want {
			t.Errorf("%s: got %q %v, want %q with %d conflicts", tc.name, got, conf, tc.want, tc.conflicts)
		}
	}
}

// A hand edit of workers and cpu_affinity and a draft edit of backend sit
// on neighbouring lines of one region: no line was changed by both.
func TestMerge3NeighbouringHandEdit(t *testing.T) {
	base := "sgwu:\n  gtpu:\n    backend: native\n    workers: 2\n    cpu_affinity: [2, 3]\n  metrics:\n    port: 9090\n"
	draft := strings.Replace(base, "backend: native", "backend: socket", 1)
	live := strings.Replace(strings.Replace(base, "workers: 2", "workers: 4", 1), "[2, 3]", "[8, 9, 10, 11]", 1)
	want := "sgwu:\n  gtpu:\n    backend: socket\n    workers: 4\n    cpu_affinity: [8, 9, 10, 11]\n  metrics:\n    port: 9090\n"
	got, conf := Merge3(base, draft, live)
	if len(conf) != 0 || got != want {
		t.Fatalf("got %q %v", got, conf)
	}
	// The other way round (live as ours, the new rendering as theirs) agrees.
	got, conf = Merge3(base, live, draft)
	if len(conf) != 0 || got != want {
		t.Fatalf("reversed: got %q %v", got, conf)
	}
}

func TestMerge3DetailPick(t *testing.T) {
	base := "a\nb\nc\nd\n"
	ours, theirs := "a\nB\nC\nd\n", "a\nX\nY\nd\n"
	got, cs := Merge3Detail(base, ours, theirs, []Side{Theirs, Ours})
	if got != "a\nX\nC\nd\n" || len(cs) != 2 {
		t.Fatalf("got %q %v", got, cs)
	}
	if cs[0].Line != 2 || cs[1].Line != 3 || cs[0].Theirs[0] != "X\n" || cs[1].Ours[0] != "C\n" {
		t.Errorf("conflicts: %+v", cs)
	}
	if got, _ := Merge3Detail(base, ours, theirs, nil); got != ours {
		t.Errorf("unanswered keeps ours: %q", got)
	}
}
