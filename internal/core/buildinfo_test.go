package core

import "testing"

func TestParseBuildInfo(t *testing.T) {
	b := ParseBuildInfo("source_name=EasyCore-gOpen5GS\nsource_repo=https://example.net/core\nsource_ref=0123456789ABCDEF0123456789abcdef01234567\nversion=2.8.0\nbuild_id=0123456789ab-00112233\nbuilt=2026-12-16T21:04:00Z\nbin_dir=/x/bin\n")
	if b.Name != "EasyCore-gOpen5GS" || b.Commit != "0123456789abcdef0123456789abcdef01234567" || b.UpstreamVersion != "2.8.0" ||
		b.Source != "built-from-source" || b.BuiltAt != "2026-12-16T21:04:00Z" || b.Upstream != "open5gs" {
		t.Fatalf("got %+v", b)
	}
	p := PackageBuildInfo("2.7.6~jammy")
	if p.Name != "Open5GS" || p.Commit != "" || p.UpstreamVersion != "2.7.6" || p.Source != "package" {
		t.Fatalf("package: %+v", p)
	}
}
