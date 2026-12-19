package core

import (
	"strings"
	"testing"
)

// A node of an HA pair differs from a single node in the db_uri lines only.
func TestRenderWithHADBURI(t *testing.T) {
	s, _ := siteL3Both()
	single, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	ha, err := RenderWith(s, RenderOptions{DBURI: HADBURI})
	if err != nil {
		t.Fatal(err)
	}
	if len(single) != len(ha) {
		t.Fatalf("file count %d vs %d", len(single), len(ha))
	}
	changed := 0
	for i := range single {
		if single[i].Path != ha[i].Path {
			t.Fatalf("file order differs at %d", i)
		}
		want := strings.ReplaceAll(single[i].Content, "db_uri: "+DefaultDBURI, "db_uri: "+HADBURI)
		if ha[i].Content != want {
			t.Errorf("%s differs beyond db_uri", single[i].Path)
		}
		if single[i].Content != ha[i].Content {
			changed++
		}
	}
	if changed != 4 {
		t.Errorf("%d files carry db_uri, want 4 (HSS, PCF, UDR, PCRF)", changed)
	}
}
