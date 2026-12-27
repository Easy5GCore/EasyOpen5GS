package provision

import (
	"context"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/network"
)

// liveAgent holds live files; plan() reads them.
type liveAgent struct {
	planAgent
	live map[string]string
}

func (a liveAgent) ReadFile(_ context.Context, p string) (*agentapi.FileInfo, error) {
	c, ok := a.live[p]
	return &agentapi.FileInfo{Path: p, Exists: ok, Content: c}, nil
}
func (a liveAgent) StatFiles(_ context.Context, paths []string) ([]agentapi.FileInfo, error) {
	out := make([]agentapi.FileInfo, len(paths))
	for i, p := range paths {
		_, ok := a.live[p]
		out[i] = agentapi.FileInfo{Path: p, Exists: ok}
	}
	return out, nil
}

func TestRenderedStates(t *testing.T) {
	s, m, owned := deployedOnA(t)
	st := stored{Site: s, Applied: &s, Deployed: true, Saved: true, Owned: owned}
	host := pairHost("192.0.2.229", "198.51.100.229", "203.0.113.48", "203.0.113.47")

	// Nothing deployed: no files.
	p := &Provisioner{agent: planAgent{st: host}, net: &planNet{cur: m}, mgmtAddr: "192.0.2.229"}
	v, err := p.renderedFrom(context.Background(), stored{}, network.Admin{}, true)
	if err != nil || v.Deployed || len(v.Files) != 0 {
		t.Fatalf("undeployed: %+v %v", v, err)
	}

	// No live files: every rendered file is missing, with hashes and text.
	v, err = p.renderedFrom(context.Background(), st, network.Admin{}, true)
	if err != nil || !v.Deployed || len(v.Files) == 0 {
		t.Fatalf("rendered: %+v %v", v, err)
	}
	live := map[string]string{}
	for _, f := range v.Files {
		if f.State != RenderedMissing || f.RenderedSHA256 == "" || f.Rendered == nil || f.LiveExists {
			t.Fatalf("%s: %+v", f.Path, f)
		}
		if f.Kind == "core" {
			live[f.Path] = *f.Rendered
		}
	}

	// The live files equal the rendering: in sync.
	p.agent = liveAgent{planAgent: planAgent{st: host}, live: live}
	v, err = p.renderedFrom(context.Background(), st, network.Admin{}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range v.Files {
		if f.Rendered != nil || f.Live != nil {
			t.Errorf("%s: content=false still returned text", f.Path)
		}
		if f.Kind == "core" && f.State != RenderedInSync {
			t.Errorf("%s: %s, want in_sync", f.Path, f.State)
		}
	}
}

func TestRenderedState(t *testing.T) {
	for _, c := range []struct {
		pf   PreviewFile
		want string
	}{
		{PreviewFile{Status: StatusNew}, RenderedMissing},
		{PreviewFile{Status: StatusDelete}, RenderedRemoved},
		{PreviewFile{Status: StatusUnchanged}, RenderedInSync},
		{PreviewFile{Status: StatusUnchanged, Edits: EditsKept}, RenderedHandEdited},
		{PreviewFile{Status: StatusChanged, Edits: EditsMerged}, RenderedHandEdited},
		{PreviewFile{Status: StatusChanged, Edits: EditsConflict}, RenderedConflict},
		{PreviewFile{Status: StatusChanged}, RenderedPending},
	} {
		if got := renderedState(c.pf); got != c.want {
			t.Errorf("%+v: %s, want %s", c.pf, got, c.want)
		}
	}
}
