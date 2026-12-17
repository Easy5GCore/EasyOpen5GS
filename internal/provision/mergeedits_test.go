package provision

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/core"
)

type baseEngine struct{ bases map[string]string }

func (e baseEngine) Reserve(...string) (func(), error) { return func() {}, nil }
func (e baseEngine) LastBase(_ context.Context, _, path string) (string, bool, error) {
	b, ok := e.bases[path]
	return b, ok, nil
}
func (e baseEngine) RecordWrite(context.Context, string, string, string, string, string, string, uint64, string) error {
	return nil
}

// The admin's edits survive a deployment: kept when the rendering didn't
// change, merged when it did elsewhere, a conflict when both changed the
// same lines (unless overwrite). A zone's serial is never an edit.
func TestMergeEdits(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	base := "a: 1\nb: 2\nc: 3\n"
	p := &Provisioner{engine: baseEngine{bases: map[string]string{"/etc/open5gs/nrf.yaml": base}}}
	run := func(rendered, live string, overwrite bool) (editOutcome, string) {
		f := core.File{Path: "/etc/open5gs/nrf.yaml", Content: rendered}
		o, err := p.mergeEdits(context.Background(), &f, live, true, overwrite, now)
		if err != nil {
			t.Fatal(err)
		}
		return o, f.Content
	}
	if o, c := run(base, base+"# mine\n", false); o.status != EditsKept || c != base+"# mine\n" {
		t.Errorf("kept: %q %q", o.status, c)
	}
	if o, c := run("a: 9\nb: 2\nc: 3\n", base+"# mine\n", false); o.status != EditsMerged || c != "a: 9\nb: 2\nc: 3\n# mine\n" || o.rendered != "a: 9\nb: 2\nc: 3\n" {
		t.Errorf("merged: %q %q", o.status, c)
	}
	if o, _ := run("a: 9\nb: 2\nc: 3\n", "a: 7\nb: 2\nc: 3\n", false); o.status != EditsConflict || len(o.conflicts) == 0 {
		t.Errorf("conflict: %q", o.status)
	}
	if o, c := run("a: 9\nb: 2\nc: 3\n", "a: 7\nb: 2\nc: 3\n", true); o.status != EditsOverwrite || c != "a: 9\nb: 2\nc: 3\n" {
		t.Errorf("overwrite: %q %q", o.status, c)
	}
	if o, c := run("a: 9\nb: 2\nc: 3\n", base, false); o.status != "" || c != "a: 9\nb: 2\nc: 3\n" {
		t.Errorf("no edits: %q %q", o.status, c)
	}

	// Zones: the serial is set from the live file, kept when nothing else
	// changed, and the recorded base carries the written serial.
	zp := core.BindZoneDir + "/db.5gc.example"
	zone := func(serial, rec string) string {
		return "@ IN SOA ns. h. (\n\t" + serial + " ; serial\n\t3600 ; refresh\n\t900 ; retry\n\t604800 ; expire\n\t300 ) ; negative TTL\n" + rec
	}
	live := zone("2026121601", "nrf IN A 10.0.0.1\n")
	p.engine = baseEngine{bases: map[string]string{zp: live}}
	f := core.File{Path: zp, Content: zone("1", "nrf IN A 10.0.0.1\n")}
	o, err := p.mergeEdits(context.Background(), &f, live, true, false, now)
	if err != nil || o.status != "" || f.Content != live || o.rendered != live {
		t.Errorf("unchanged zone: %q %v %q", o.status, f.Content == live, o.rendered)
	}
	f = core.File{Path: zp, Content: zone("1", "nrf IN A 10.0.0.2\n")}
	o, _ = p.mergeEdits(context.Background(), &f, live, true, false, now)
	if o.status != "" || !strings.Contains(f.Content, "2026121701 ; serial") || o.rendered != f.Content {
		t.Errorf("changed zone: %q %q", o.status, f.Content)
	}
}

// A base recorded with another serial (an earlier deployment) is not an
// edit either.
func TestMergeEditsZoneBaseSerial(t *testing.T) {
	zp := core.BindZoneDir + "/db.5gc.example"
	zone := func(serial, rec string) string {
		return "@ IN SOA ns. h. (\n\t" + serial + " ; serial\n\t300 ) ; negative TTL\n" + rec
	}
	live := zone("2026121701", "nrf IN A 10.0.0.1\n")
	p := &Provisioner{engine: baseEngine{bases: map[string]string{zp: zone("1", "nrf IN A 10.0.0.1\n")}}}
	f := core.File{Path: zp, Content: zone("1", "nrf IN A 10.0.0.1\n")}
	o, err := p.mergeEdits(context.Background(), &f, live, true, false, time.Now())
	if err != nil || o.status != "" || f.Content != live {
		t.Errorf("status %q, content kept %v", o.status, f.Content == live)
	}
}
