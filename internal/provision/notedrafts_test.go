package provision

import (
	"testing"

	"github.com/paulmataruso/easyopen5gs/internal/configengine"
)

// The core review lists open component drafts and marks the files the
// deployment rewrites (their drafts go stale) and those already stale.
func TestPreviewNoteDrafts(t *testing.T) {
	pv := &Preview{Files: []PreviewFile{
		{Path: "/etc/open5gs/upf.yaml", Status: StatusChanged},
		{Path: "/etc/open5gs/amf.yaml", Status: StatusUnchanged},
	}}
	pv.NoteDrafts([]configengine.OpenDraft{
		{Component: "upf", Title: "UPF", Files: []configengine.OpenDraftFile{{Path: "/etc/open5gs/upf.yaml"}}},
		{Component: "amf", Title: "AMF", Files: []configengine.OpenDraftFile{{Path: "/etc/open5gs/amf.yaml", Stale: true}}},
	})
	if len(pv.ComponentDrafts) != 2 {
		t.Fatalf("%+v", pv.ComponentDrafts)
	}
	upf, amf := pv.ComponentDrafts[0], pv.ComponentDrafts[1]
	if len(upf.Touched) != 1 || len(upf.Stale) != 0 {
		t.Errorf("upf: %+v", upf)
	}
	if len(amf.Touched) != 0 || len(amf.Stale) != 1 {
		t.Errorf("amf: %+v", amf)
	}
	pv.NoteDrafts(nil)
	if pv.ComponentDrafts != nil {
		t.Error("no drafts should leave the list empty")
	}
}
