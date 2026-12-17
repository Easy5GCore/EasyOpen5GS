package textmerge

import "testing"

func TestMerge3(t *testing.T) {
	base := "a\nb\nc\nd\n"
	got, conf := Merge3(base, "a\nB\nc\nd\n", "a\nb\nc\nD\n")
	if len(conf) != 0 || got != "a\nB\nc\nD\n" {
		t.Errorf("separate edits: %q %v", got, conf)
	}
	// Like diff3, edits with no unchanged line between them overlap.
	if _, conf := Merge3(base, "a\nB\nc\nd\n", "a\nb\nC\nd\n"); len(conf) != 1 {
		t.Errorf("adjacent edits: %v", conf)
	}
	if _, conf := Merge3(base, "a\nB\nc\nd\n", "a\nX\nc\nd\n"); len(conf) != 1 {
		t.Errorf("overlapping edits: %v", conf)
	}
	if got, conf := Merge3(base, "a\nB\nc\nd\n", "a\nB\nc\nd\n"); len(conf) != 0 || got != "a\nB\nc\nd\n" {
		t.Errorf("same edit: %q %v", got, conf)
	}
}
