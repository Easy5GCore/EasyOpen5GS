package provision

import (
	"context"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

// writeAgent records the files written (or refuses them).
type writeAgent struct {
	jobs.AgentClient
	files  map[string]string
	refuse error
}

func (a *writeAgent) WriteFiles(_ context.Context, req agentapi.FileWriteBatchRequest) ([]agentapi.FileInfo, error) {
	if a.refuse != nil {
		return nil, a.refuse
	}
	var out []agentapi.FileInfo
	for _, f := range req.Files {
		a.files[f.Path] = f.Content
		out = append(out, agentapi.FileInfo{Path: f.Path, Exists: true, SHA256: shaOf(f.Content)})
	}
	return out, nil
}

func TestChronyComponentFiles(t *testing.T) {
	for path, want := range map[string]bool{
		"/etc/chrony/chrony.conf":                           true,
		"/etc/chrony/conf.d/easyopen5gs.conf":               true,
		"/etc/chrony/conf.d/easyopen5gs-ntp.conf":           true,
		"/etc/chrony/sources.d/easyopen5gs.sources":         true,
		"/etc/chrony/chrony.keys":                           false,
		"/etc/chrony/conf.d/x/y.conf":                       false,
		"/etc/chrony/conf.d/.easyopen5gs-check-1/a.conf":    false,
		"/etc/chrony/sources.d/ubuntu-ntp-pools.sources.di": false,
	} {
		if got := component(path) == "chrony"; got != want {
			t.Errorf("%s: chrony component %t, want %t", path, got, want)
		}
	}
}

// The Chrony page's settings on the active node reach the standby; a file
// the active node never recorded is left alone; edits made by hand on the
// standby stay; a refusal by this node's agent is reported, not fatal.
func TestStandbyChrony(t *testing.T) {
	activeOwn := "# EasyOpen5GS\nallow 192.0.2.0/24\nmaxdistance 16\n"
	h := history{
		chronyconf.OwnConf:  {Live: activeOwn, LiveID: 5, HasLive: true},
		chronyconf.MainFile: {Live: "confdir /etc/chrony/conf.d\nmakestep 1 3\n", LiveID: 6, HasLive: true},
	}
	files := map[string]string{
		chronyconf.MainFile:   "confdir /etc/chrony/conf.d\nmakestep 1 3\n",
		chronyconf.OwnSources: "server 198.51.100.1 iburst\n",
	}
	w := &writeAgent{files: files}
	p := &Provisioner{agent: fileAgent{files: files}, traced: w, pair: dbPairSource{history: h.read}}
	sb := newStandby(nil)
	rep := &StandbyReport{}
	changed, err := p.standbyChrony(context.Background(), sb, rep)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0] != chronyconf.OwnConf || files[chronyconf.OwnConf] != activeOwn {
		t.Fatalf("changed %v, files %v", changed, files)
	}
	if files[chronyconf.OwnSources] != "server 198.51.100.1 iburst\n" {
		t.Errorf("a file the active node never recorded changed: %q", files[chronyconf.OwnSources])
	}
	if sf := sb.files[chronyconf.OwnConf]; sf == nil || !sf.record || sf.target != activeOwn || len(sb.extra) != 3 {
		t.Fatalf("record %+v extra %v", sf, sb.extra)
	}

	// A hand edit here since the last write stays; the active node's
	// change is merged onto it.
	files[chronyconf.OwnConf] = "local stratum 10\n" + activeOwn
	h[chronyconf.OwnConf] = configengine.FileRecord{Live: activeOwn + "allow 203.0.113.0/24\n", LiveID: 9, HasLive: true}
	sb = newStandby(map[string]string{chronyconf.OwnConf: activeOwn})
	if _, err := p.standbyChrony(context.Background(), sb, &StandbyReport{}); err != nil {
		t.Fatal(err)
	}
	if got := files[chronyconf.OwnConf]; got != "local stratum 10\n"+activeOwn+"allow 203.0.113.0/24\n" {
		t.Fatalf("merged:\n%s", got)
	}
	if !sb.files[chronyconf.OwnConf].own {
		t.Error("own edits not reported")
	}

	// Refused (an NTS certificate this node lacks): reported, nothing
	// recorded as written, no error.
	h[chronyconf.OwnConf] = configengine.FileRecord{Live: "ntsservercert /etc/chrony/nts/a.crt\n", LiveID: 11, HasLive: true}
	w.refuse = &agentapi.RemoteError{Status: 400, Code: "invalid", Msg: "no such certificate"}
	sb, rep = newStandby(nil), &StandbyReport{}
	changed, err = p.standbyChrony(context.Background(), sb, rep)
	if err != nil || len(changed) != 0 || sb.files[chronyconf.OwnConf].record || len(rep.Lines) == 0 {
		t.Fatalf("refused: %v %v %+v %v", changed, err, sb.files[chronyconf.OwnConf], rep.Lines)
	}
}
