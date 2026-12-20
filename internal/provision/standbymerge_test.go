package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// fileAgent is the host's files for the provisioner (StatFiles and
// ReadFile only).
type fileAgent struct {
	Agent
	files map[string]string
}

func (a fileAgent) StatFiles(_ context.Context, paths []string) ([]agentapi.FileInfo, error) {
	var out []agentapi.FileInfo
	for _, p := range paths {
		c, ok := a.files[p]
		fi := agentapi.FileInfo{Path: p, Exists: ok}
		if ok {
			fi.SHA256 = shaOf(c)
		}
		out = append(out, fi)
	}
	return out, nil
}

func (a fileAgent) ReadFile(_ context.Context, p string) (*agentapi.FileInfo, error) {
	c, ok := a.files[p]
	if !ok {
		return &agentapi.FileInfo{Path: p}, nil
	}
	return &agentapi.FileInfo{Path: p, Exists: true, Content: c, SHA256: shaOf(c)}, nil
}

// history is the configuration history of component files as the active node
// recorded it (base: its rendering; live: its live file, ids in order).
type history map[string]configengine.FileRecord

func (h history) read(_ context.Context, _, path string) (configengine.FileRecord, error) {
	return h[path], nil
}

type secretMap map[string]string

func (m secretMap) GetMany(_ context.Context, names []string) (map[string]string, error) {
	out := map[string]string{}
	for _, n := range names {
		if v, ok := m[n]; ok {
			out[n] = v
		}
	}
	return out, nil
}

func newStandby(last map[string]string) *standbyState {
	if last == nil {
		last = map[string]string{}
	}
	return &standbyState{last: last, files: map[string]*standbyFile{}, now: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
}

// render runs the standby's decision for one file: rendered is this node's
// rendering, live (with ok) its live file. It returns what is written.
func render(t *testing.T, p *Provisioner, sb *standbyState, path, rendered, live string, liveOK bool) (string, *standbyFile) {
	t.Helper()
	f := core.File{Path: path, Content: rendered}
	if _, err := p.standbyEdits(context.Background(), sb, &f, live, liveOK); err != nil {
		t.Fatal(err)
	}
	return f.Content, sb.files[path]
}

const sgwuPath = "/etc/open5gs/sgwu.yaml"

// The SGW-U's renderings (documentation addresses).
const sgwuRendered = `logger:
  file:
    path: /var/log/open5gs/sgwu.log
sgwu:
  pfcp:
    server:
      - address: 192.0.2.10
  gtpu:
    server:
      - address: 192.0.2.11
`

// A hand edit on the active node (a socket buffer the plan has no field for)
// reaches the standby's file: the history replicates the active node's
// rendering and its live file, and the standby carries the edit over onto
// its own rendering.
func TestStandbyCarriesActiveHandEdit(t *testing.T) {
	edited := strings.Replace(sgwuRendered, "      - address: 192.0.2.11\n", "      - address: 192.0.2.11\n        receive_buffer: 4194304\n", 1)
	h := history{sgwuPath: {Base: sgwuRendered, BaseID: 10, HasBase: true, Live: edited, LiveID: 12, HasLive: true}}
	p := &Provisioner{pair: dbPairSource{history: h.read}}
	sb := newStandby(nil)
	// This node's file is still the plain rendering (an earlier render).
	got, sf := render(t, p, sb, sgwuPath, sgwuRendered, sgwuRendered, true)
	if got != edited {
		t.Fatalf("written:\n%s\nwant the active node's file:\n%s", got, edited)
	}
	if !sf.fromActive || sf.own || !sf.record || sf.target != edited {
		t.Fatalf("outcome %+v", sf)
	}
	// Without edits on the active node the rendering is written.
	h[sgwuPath] = configengine.FileRecord{Base: sgwuRendered, BaseID: 10, HasBase: true, Live: sgwuRendered, LiveID: 10, HasLive: true}
	if got, sf := render(t, p, newStandby(nil), sgwuPath, sgwuRendered, edited, true); got != sgwuRendered || sf.fromActive {
		t.Fatalf("no edits on the active node: %q %+v", got, sf)
	}
}

// Only values that genuinely differ between the nodes' renderings stay this
// node's own: the active node's edits elsewhere are carried over, and where
// an edit on the active node touched a value of this node's own rendering,
// this node's value stays (and the render says so).
func TestStandbyKeepsNodeSpecificValues(t *testing.T) {
	path := "/etc/open5gs/example.yaml"
	baseA := "a: 1\nnode: A\nb: 2\n"
	liveA := "a: 1\nnode: A\nb: 2\nextra: on\n"
	renderedB := "a: 1\nnode: B\nb: 2\n"
	h := history{path: {Base: baseA, BaseID: 3, HasBase: true, Live: liveA, LiveID: 4, HasLive: true}}
	p := &Provisioner{pair: dbPairSource{history: h.read}}
	got, sf := render(t, p, newStandby(nil), path, renderedB, renderedB, true)
	if got != "a: 1\nnode: B\nb: 2\nextra: on\n" || len(sf.notes) != 0 {
		t.Fatalf("written %q notes %v", got, sf.notes)
	}
	// The edit on the active node changed the node's own line too.
	h[path] = configengine.FileRecord{Base: baseA, BaseID: 3, HasBase: true, Live: "a: 7\nnode: A-edited\nb: 2\n", LiveID: 4, HasLive: true}
	got, sf = render(t, p, newStandby(nil), path, renderedB, renderedB, true)
	if got != "a: 7\nnode: B\nb: 2\n" || len(sf.notes) != 1 || !strings.Contains(sf.notes[0], "keeps its own values") {
		t.Fatalf("written %q notes %v", got, sf.notes)
	}
}

// Edits made by hand on the standby itself are kept, like on any node: the
// standby merges them onto the pair's content from what it last wrote. A
// conflicting change of the pair leaves this node's line. With no record of
// what it wrote (the first render after the join) the pair's content
// replaces the file.
func TestStandbyKeepsOwnHandEdits(t *testing.T) {
	path := "/etc/open5gs/example.yaml"
	v1 := "a: 1\nb: 2\nc: 3\n"
	v2 := "a: 9\nb: 2\nc: 3\n" // the pair changed a (a deployment on the active node)
	mine := "a: 1\nb: 2\nc: 3\n# tuned here\n"
	h := history{path: {Base: v2, BaseID: 5, HasBase: true, Live: v2, LiveID: 5, HasLive: true}}
	p := &Provisioner{pair: dbPairSource{history: h.read}}

	got, sf := render(t, p, newStandby(map[string]string{path: v1}), path, v2, mine, true)
	if got != "a: 9\nb: 2\nc: 3\n# tuned here\n" || !sf.own || sf.target != v2 {
		t.Fatalf("merged %q %+v", got, sf)
	}
	// The same line changed here and by the pair: this node's line stays.
	got, sf = render(t, p, newStandby(map[string]string{path: v1}), path, v2, "a: 5\nb: 2\nc: 3\n", true)
	if got != "a: 5\nb: 2\nc: 3\n" || !sf.own || len(sf.notes) != 1 || !strings.Contains(sf.notes[0], "this node's lines stay") {
		t.Fatalf("conflict %q %+v", got, sf)
	}
	// What was written last: no edits here.
	if got, sf := render(t, p, newStandby(map[string]string{path: v1}), path, v2, v1, true); got != v2 || sf.own {
		t.Fatalf("unedited %q %+v", got, sf)
	}
	// No record yet: the pair's content.
	if got, sf := render(t, p, newStandby(nil), path, v2, mine, true); got != v2 || sf.own {
		t.Fatalf("no record %q %+v", got, sf)
	}
}

// A record that is mid-update (a deployment's rendering newer than the live
// state recorded with it) or that names a secret the store lacks is not
// used: the file stays as it is and is not recorded as written.
func TestStandbySkipsUnusableRecord(t *testing.T) {
	h := history{sgwuPath: {Base: "new\n", BaseID: 20, HasBase: true, Live: "old\n", LiveID: 19, HasLive: true}}
	p := &Provisioner{pair: dbPairSource{history: h.read}}
	got, sf := render(t, p, newStandby(nil), sgwuPath, "new\n", "current\n", true)
	if got != "current\n" || sf.record || len(sf.notes) != 1 || !strings.Contains(sf.notes[0], "being recorded") {
		t.Fatalf("pending: %q %+v", got, sf)
	}
	// A placeholder is filled from the secret store; a missing one skips.
	h[sgwuPath] = configengine.FileRecord{Base: "k: v\n", BaseID: 1, HasBase: true, Live: "k: v\npassword: «secret:example.password»\n", LiveID: 2, HasLive: true}
	p.pair = dbPairSource{history: h.read, secrets: secretMap{"example.password": "s3cret"}}
	if got, _ := render(t, p, newStandby(nil), sgwuPath, "k: v\n", "k: v\n", true); got != "k: v\npassword: s3cret\n" {
		t.Fatalf("filled: %q", got)
	}
	p.pair = dbPairSource{history: h.read, secrets: secretMap{}}
	if got, sf := render(t, p, newStandby(nil), sgwuPath, "k: v\n", "k: v\n", true); got != "k: v\n" || sf.record {
		t.Fatalf("missing secret: %q %+v", got, sf)
	}
	// A read error fails the render (it runs again on the timer).
	p.pair = dbPairSource{history: func(context.Context, string, string) (configengine.FileRecord, error) {
		return configengine.FileRecord{}, errors.New("connection refused")
	}}
	f := core.File{Path: sgwuPath, Content: "x\n"}
	if _, err := p.standbyEdits(context.Background(), newStandby(nil), &f, "", false); err == nil {
		t.Fatal("no error")
	}
}

// A zone file takes the active node's serial: no edit there, and the file is
// the active node's exactly.
func TestStandbyZoneSerial(t *testing.T) {
	zp := core.BindZoneDir + "/db.5gc.example"
	zone := func(serial, rec string) string {
		return "@ IN SOA ns. h. (\n\t" + serial + " ; serial\n\t300 ) ; negative TTL\n" + rec
	}
	liveA := zone("2026121905", "nrf IN A 192.0.2.1\n")
	h := history{zp: {Base: zone("2026121905", "nrf IN A 192.0.2.1\n"), BaseID: 2, HasBase: true, Live: liveA, LiveID: 2, HasLive: true}}
	p := &Provisioner{pair: dbPairSource{history: h.read}}
	got, sf := render(t, p, newStandby(nil), zp, zone("1", "nrf IN A 192.0.2.1\n"), zone("2026121801", "nrf IN A 192.0.2.1\n"), true)
	if got != liveA || sf.fromActive {
		t.Fatalf("zone %q %+v", got, sf)
	}
}

// A file without a component, end to end: the active node's deployment
// records the rendering and the file as written; a hand edit there is
// recorded by RecordLiveFiles (its API, every 20 s); the standby's next
// render carries it over.
func TestStandbyFileWithoutComponent(t *testing.T) {
	path := core.SysctlPath
	rendered := "net.ipv4.ip_forward = 1\n"
	bases := memBases{}
	host := map[string]string{path: rendered}
	a := &Provisioner{fileBases: bases, agent: fileAgent{files: host}}
	pl := &plan{rendered: map[string]string{path: rendered}}
	a.recordFileBase(context.Background(), pl, core.File{Path: path, Content: rendered}, shaOf(rendered), map[string]fileBase{})

	// Nothing changed: nothing to record.
	if got, err := a.RecordLiveFiles(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("recorded %v err %v", got, err)
	}
	edited := rendered + "net.core.rmem_max = 4194304\n"
	host[path] = edited
	if got, err := a.RecordLiveFiles(context.Background()); err != nil || len(got) != 1 || got[0] != path {
		t.Fatalf("recorded %v err %v", got, err)
	}
	if got, _ := a.RecordLiveFiles(context.Background()); len(got) != 0 {
		t.Fatalf("recorded again: %v", got)
	}

	// The standby reads the same (replicated) rows.
	b := &Provisioner{pair: dbPairSource{bases: bases}}
	got, sf := render(t, b, newStandby(nil), path, rendered, rendered, true)
	if got != edited || !sf.fromActive {
		t.Fatalf("standby wrote %q %+v", got, sf)
	}
	// A row recorded before the live columns existed: the rendering.
	delete(bases, liveKey(path))
	if got, _ := render(t, b, newStandby(nil), path, rendered, edited, true); got != rendered {
		t.Fatalf("no live record: %q", got)
	}
}

// A deployment that records the row while RecordLiveFiles runs wins: the
// update expects the sha256 it read.
func TestRecordLiveFilesYieldsToDeployment(t *testing.T) {
	path := core.SysctlPath
	bases := memBases{path: "r1\n", liveKey(path): "r1\n"}
	if ok, err := bases.updateLive(context.Background(), path, "hand\n", shaOf("hand\n"), shaOf("stale\n")); ok || err != nil {
		t.Fatalf("updated with a stale expectation: %v %v", ok, err)
	}
	if bases[liveKey(path)] != "r1\n" {
		t.Fatalf("live %q", bases[liveKey(path)])
	}
}

// The node-local record of what the standby wrote: what this render wrote
// replaces it, files left alone keep their earlier record, files the plan
// no longer has are dropped; the API of an active node removes it.
func TestStandbyRecords(t *testing.T) {
	dir := t.TempDir()
	p := &Provisioner{stateDir: dir}
	path := p.standbyRecordPath()
	if m, err := loadStandbyRecords(path); err != nil || len(m) != 0 {
		t.Fatalf("missing record: %v %v", m, err)
	}
	sb := newStandby(map[string]string{"/a": "old a\n", "/b": "old b\n", "/gone": "x\n"})
	sb.files["/a"] = &standbyFile{target: "new a\n", record: true, fromActive: true}
	sb.files["/b"] = &standbyFile{notes: []string{"/b left as it is this time: busy"}}
	pl := &plan{files: []core.File{{Path: "/a"}, {Path: "/b"}}}
	rep := &StandbyReport{}
	p.recordStandby(rep, sb, pl, path)
	m, err := loadStandbyRecords(path)
	if err != nil || len(m) != 2 || m["/a"] != "new a\n" || m["/b"] != "old b\n" {
		t.Fatalf("record %v %v", m, err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", st, err)
	}
	text := strings.Join(rep.Lines, "\n")
	if !strings.Contains(text, "/b left as it is") || !strings.Contains(text, "1 files carry the active node's hand edits: /a") {
		t.Fatalf("report:\n%s", text)
	}
	if err := RemoveStandbyRecords(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, StandbyRecordName)); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
	if err := RemoveStandbyRecords(dir); err != nil {
		t.Fatalf("removing twice: %v", err)
	}
}
