package api

import (
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The Server tab of the Speed tests page saves the core plan (PUT /core/site):
// its test parameters pass the schema inside their ranges and are refused
// outside them (the same limits the plan validation enforces).
func TestSpeedTestServerFieldsSchema(t *testing.T) {
	base := core.Defaults(core.HostFacts{
		Interfaces:       []core.HostIf{{Name: "eth0", Kind: "ethernet", Addresses: []string{"192.0.2.10/24"}}},
		DefaultInterface: "eth0", MgmtAddress: "192.0.2.10/24", CPUs: 8,
	})
	// Only the speedtest fields count: a bare Defaults plan has unrelated nulls.
	mine := func(s core.Site) string {
		var out []string
		for _, e := range siteSchemaErrors(t, s) {
			if strings.Contains(e, "speedtest") {
				out = append(out, e)
			}
		}
		return strings.Join(out, "\n")
	}
	ok := base.Clone()
	ok.SpeedTest = core.SpeedTest{Port: 8080, DownloadSeconds: 20, UploadSeconds: 10, DownloadStreams: 8, UploadStreams: 4,
		PingCount: 20, ChunkMiB: 50, Overhead: 1.1, LogDisabled: true}
	if errs := mine(ok); errs != "" {
		t.Fatalf("valid parameters refused: %s", errs)
	}
	for name, st := range map[string]core.SpeedTest{
		"download_seconds":      {DownloadSeconds: 301},
		"upload_seconds":        {UploadSeconds: -1},
		"download_streams":      {DownloadStreams: 33},
		"upload_streams":        {UploadStreams: 33},
		"ping_count":            {PingCount: 101},
		"chunk_mib":             {ChunkMiB: 1025},
		"overhead_compensation": {Overhead: 2.5},
	} {
		bad := base.Clone()
		bad.SpeedTest = st
		if errs := mine(bad); !strings.Contains(errs, name) {
			t.Errorf("%s out of range was not refused: %q", name, errs)
		}
	}
}
