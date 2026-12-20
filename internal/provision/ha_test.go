package provision

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

const haNodeYAML = `id: a
hostname: core-a
management: 192.0.2.229
transit: 198.51.100.229
loopback: 203.0.113.47
link: 203.0.113.48
peer:
  id: b
  hostname: core-b
  management: 192.0.2.231
  transit: 198.51.100.231
  loopback: 203.0.113.30
  link: 203.0.113.31
  vmid: 202
`

func TestHAUnitFiles(t *testing.T) {
	old := haNodePath
	t.Cleanup(func() { haNodePath = old })
	s := core.Site{CoreType: core.Core5G}
	core.Normalize(&s)

	haNodePath = filepath.Join(t.TempDir(), "node.yaml")
	if files, err := haUnitFiles(s); err != nil || len(files) != 0 {
		t.Fatalf("a single node renders no HA unit files: %v %v", files, err)
	}
	if err := os.WriteFile(haNodePath, []byte(haNodeYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := haUnitFiles(s)
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	for _, f := range files {
		paths[f.Path] = true
	}
	for _, want := range []string{
		"/etc/systemd/system/easyopen5gs-ha-active.target",
		"/etc/systemd/system/open5gs-amfd.service.d/20-easyopen5gs-ha.conf",
		"/etc/systemd/system/" + core.DNSUnit + ".d/20-easyopen5gs-ha.conf",
	} {
		if !paths[want] {
			t.Errorf("missing %s in %v", want, paths)
		}
	}
	for p := range paths {
		if strings.Contains(p, "nat") || strings.Contains(p, "mongod") {
			t.Errorf("%s: runs on both nodes", p)
		}
	}
	if err := os.WriteFile(haNodePath, []byte("id: z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := haUnitFiles(s); err == nil {
		t.Fatal("an invalid node.yaml must fail the plan, not render a single node")
	}
}

func TestHARenderOptions(t *testing.T) {
	old := haNodePath
	t.Cleanup(func() { haNodePath = old })
	haNodePath = filepath.Join(t.TempDir(), "node.yaml")
	if o, err := renderOptions(); err != nil || o != (core.RenderOptions{}) {
		t.Fatalf("a single node renders with the default options: %+v %v", o, err)
	}
	if err := os.WriteFile(haNodePath, []byte(haNodeYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, err := renderOptions(); err != nil || o.DBURI != core.HADBURI {
		t.Fatalf("an HA node reads its own MongoDB directly: %+v %v", o, err)
	}
	if err := os.WriteFile(haNodePath, []byte("id: z\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderOptions(); err == nil {
		t.Fatal("an invalid node.yaml must fail the plan")
	}
}
