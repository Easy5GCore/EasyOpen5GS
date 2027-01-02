package provision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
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
		o, err := p.mergeEdits(context.Background(), &f, live, true, overwrite, now, "")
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
	o, err := p.mergeEdits(context.Background(), &f, live, true, false, now, "")
	if err != nil || o.status != "" || f.Content != live || o.rendered != live {
		t.Errorf("unchanged zone: %q %v %q", o.status, f.Content == live, o.rendered)
	}
	f = core.File{Path: zp, Content: zone("1", "nrf IN A 10.0.0.2\n")}
	o, _ = p.mergeEdits(context.Background(), &f, live, true, false, now, "")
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
	o, err := p.mergeEdits(context.Background(), &f, live, true, false, time.Now(), "")
	if err != nil || o.status != "" || f.Content != live {
		t.Errorf("status %q, content kept %v", o.status, f.Content == live)
	}
}

// memBases is core_file_bases in memory: the base of each path, and its
// live content in live (when recorded).
type memBases map[string]string

func (m memBases) load(_ context.Context, p string) (fileRecord, bool, error) {
	c, ok := m[p]
	r := fileRecord{base: c}
	if l, has := m[liveKey(p)]; has {
		r.live, r.liveSHA = l, shaOf(l)
	}
	return r, ok, nil
}
func (m memBases) save(_ context.Context, p string, r fileRecord) error {
	m[p] = r.base
	delete(m, liveKey(p))
	if r.liveSHA != "" {
		m[liveKey(p)] = r.live
	}
	return nil
}
func (m memBases) delete(_ context.Context, p string) error {
	delete(m, p)
	delete(m, liveKey(p))
	return nil
}
func (m memBases) lives(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for p := range m {
		if strings.HasPrefix(p, "live:") {
			continue
		}
		out[p] = ""
		if l, ok := m[liveKey(p)]; ok {
			out[p] = shaOf(l)
		}
	}
	return out, nil
}
func (m memBases) updateLive(_ context.Context, p, live, sha, expect string) (bool, error) {
	cur := ""
	if l, ok := m[liveKey(p)]; ok {
		cur = shaOf(l)
	}
	if _, ok := m[p]; !ok || cur != expect {
		return false, nil
	}
	m[liveKey(p)] = live
	return true, nil
}

func liveKey(p string) string { return "live:" + p }

func shaOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// A file without a component (a systemd network file) keeps hand edits too,
// from the base the deployment recorded; with no base yet the rendering
// replaces it, as before, and the base is recorded from then on.
func TestMergeEditsFileWithoutComponent(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	path := "/etc/systemd/network/99-example.netdev"
	base := "[NetDev]\nName=dummy0\nKind=dummy\n\n[Extra]\nMTU=1500\n"
	bases := memBases{}
	p := &Provisioner{fileBases: bases}
	run := func(rendered, live string, overwrite bool) (editOutcome, string) {
		f := core.File{Path: path, Content: rendered}
		o, err := p.mergeEdits(context.Background(), &f, live, true, overwrite, now, "")
		if err != nil {
			t.Fatal(err)
		}
		return o, f.Content
	}
	// No base yet: replaced without a conflict, whatever the file holds.
	if o, c := run(base, "# hand edit\n", false); o.status != "" || c != base {
		t.Errorf("first deployment: %q %q", o.status, c)
	}
	bases[path] = base
	if o, c := run(base, base+"# mine\n", false); o.status != EditsKept || c != base+"# mine\n" {
		t.Errorf("kept: %q %q", o.status, c)
	}
	rendered := strings.Replace(base, "Name=dummy0", "Name=dummy1", 1)
	hand := strings.Replace(base, "MTU=1500", "MTU=9000", 1)
	if o, c := run(rendered, hand, false); o.status != EditsMerged || c != strings.Replace(rendered, "MTU=1500", "MTU=9000", 1) {
		t.Errorf("merged: %q %q", o.status, c)
	}
	if o, _ := run(strings.Replace(base, "MTU=1500", "MTU=1400", 1), hand, false); o.status != EditsConflict {
		t.Errorf("conflict: %q", o.status)
	}
	// Neighbouring lines changed on each side merge now.
	if o, c := run(strings.Replace(base, "Kind=dummy", "Kind=bridge", 1), strings.Replace(base, "Name=dummy0", "Name=mine", 1), false); o.status != EditsMerged || !strings.Contains(c, "Name=mine") || !strings.Contains(c, "Kind=bridge") {
		t.Errorf("neighbours: %q %q", o.status, c)
	}
}

// A deployment records the rendering as the base of a file without a
// component and remembers the earlier base for a rollback.
func TestRecordFileBase(t *testing.T) {
	path := "/etc/systemd/network/99-example.netdev"
	bases := memBases{path: "old\n"}
	p := &Provisioner{fileBases: bases}
	pl := &plan{rendered: map[string]string{path: "rendering\n"}}
	prev := map[string]fileBase{}
	p.recordFileBase(context.Background(), pl, core.File{Path: path, Content: "rendering\n# mine\n"}, shaOf("rendering\n# mine\n"), prev)
	if bases[path] != "rendering\n" || prev[path] != (fileBase{fileRecord{base: "old\n"}, true}) {
		t.Errorf("base %q prev %+v", bases[path], prev[path])
	}
	// The file as written is its live content, recorded with the base.
	if bases[liveKey(path)] != "rendering\n# mine\n" {
		t.Errorf("live %q", bases[liveKey(path)])
	}
	// A rollback puts the earlier row back: base and live content.
	if err := p.restoreFileBase(context.Background(), path, prev[path]); err != nil || bases[path] != "old\n" || hasKey(bases, liveKey(path)) {
		t.Errorf("restored %q live %v err %v", bases[path], hasKey(bases, liveKey(path)), err)
	}
	// A component file is left to the configuration history.
	p.recordFileBase(context.Background(), pl, core.File{Path: "/etc/open5gs/nrf.yaml", Content: "x"}, "", prev)
	if _, ok := bases["/etc/open5gs/nrf.yaml"]; ok {
		t.Error("recorded a component file")
	}
}
