package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGithubRepoOfPrefersOrigin(t *testing.T) {
	cases := []struct{ config, want string }{
		{"[remote \"upstream\"]\n\turl = https://github.com/upstream-org/Fork.git\n[remote \"origin\"]\n\turl = https://github.com/owner/Fork.git\n", "owner/Fork"},
		{"[remote \"upstream\"]\n\turl = https://github.com/upstream-org/Fork.git\n", "upstream-org/Fork"},
		{"[core]\n\tbare = false\n", ""},
	}
	for _, c := range cases {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".git", "config"), []byte(c.config), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := githubRepoOf(root); got != c.want {
			t.Errorf("githubRepoOf(%q) = %q, want %q", c.config, got, c.want)
		}
	}
}
