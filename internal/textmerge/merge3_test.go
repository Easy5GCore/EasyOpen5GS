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

func TestMerge3SameChangeWithComment(t *testing.T) {
	base := "sgwu:\n  performance:\n    backend: native\n  pfcp:\n"
	ours := "sgwu:\n  performance:\n    backend: native\n    receive_buffer: 4194304   # raised by hand\n  pfcp:\n"
	theirs := "sgwu:\n  performance:\n    backend: native\n    receive_buffer: 4194304\n  pfcp:\n"
	got, conflicts := Merge3(base, ours, theirs)
	if len(conflicts) != 0 || got != ours {
		t.Fatalf("same setting, comment only on ours: got %q, conflicts %v", got, conflicts)
	}
	// A replaced line: ours keeps its comment when the values agree.
	base = "a: 1\nb: 2\n"
	got, conflicts = Merge3(base, "a: 1\nb: 3 # why\n", "a: 1\nb: 3\n")
	if len(conflicts) != 0 || got != "a: 1\nb: 3 # why\n" {
		t.Fatalf("replaced line: got %q, conflicts %v", got, conflicts)
	}
	// Different values are still a conflict, comment or not.
	if _, conflicts = Merge3(base, "a: 1\nb: 3 # why\n", "a: 1\nb: 4\n"); len(conflicts) != 1 {
		t.Fatalf("different values: conflicts %v", conflicts)
	}
}

func TestSameLine(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"x: 1\n", "x: 1\n", true},
		{"x: 1   # note\n", "x: 1\n", true},
		{"x: 1\t# note\n", "x: 1 # other\n", true},
		{"x: 1\n", "x: 2 # note\n", false},
		{"# one\n", "# two\n", false},
		{"\n", "  \n", false},
		{"url: http://h/#frag\n", "url: http://h/\n", false},
		{`x: "a # b"` + "\n", `x: "a` + "\n", false},
		{`x: "a # b" # c` + "\n", `x: "a # b"` + "\n", true},
	} {
		if got := sameLine(c.a, c.b); got != c.want {
			t.Errorf("sameLine(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
