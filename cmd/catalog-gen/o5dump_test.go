package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestO5Dump lists every key the parsers of an Open5GS source tree accept
// ("nf path hints enum file:line"), to compare two trees (Open5GS and a
// fork) by hand: O5SRC=/path/to/tree go test -run O5Dump ./cmd/catalog-gen
func TestO5Dump(t *testing.T) {
	root := os.Getenv("O5SRC")
	if root == "" {
		t.Skip("set O5SRC to an Open5GS source tree")
	}
	src, err := treeSources(root, o5ParserFile)
	if err != nil {
		t.Fatal(err)
	}
	var ps []string
	for nf, ks := range o5Keys(src) {
		for p, k := range ks {
			var h []string
			for x := range k.Hints {
				h = append(h, x)
			}
			sort.Strings(h)
			ps = append(ps, fmt.Sprintf("%s\t%s\t%s\t%s\t%s:%d", nf, p, strings.Join(h, ","), strings.Join(k.Enum, "|"), k.File, k.Line))
		}
	}
	sort.Strings(ps)
	fmt.Println(strings.Join(ps, "\n"))
}
