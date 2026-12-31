package core

import (
	"regexp"
	"strings"
)

// BuildInfo identifies the 4G/5G core this host runs: a source build of
// Open5GS or a fork of it (the build stamp, BuildStampPath), or the Open5GS
// packages. GET /core/host and the link's core manifest report it.
type BuildInfo struct {
	Name            string `json:"name" example:"EasyCore-gOpen5GS" doc:"The core's name: the source build's (e.g. a fork of Open5GS), or Open5GS for the packages"`
	Upstream        string `json:"upstream" example:"open5gs" doc:"The project it is compatible with"`
	UpstreamVersion string `json:"upstream_version" example:"2.8.0" doc:"The Open5GS version line it is compatible with (major.minor.patch)"`
	Version         string `json:"version" example:"2.8.0" doc:"The build's own version string"`
	Commit          string `json:"commit" example:"0123456789abcdef0123456789abcdef01234567" doc:"The exact source commit (40 hex digits); empty for the packages"`
	Repo            string `json:"repo,omitempty" required:"false" doc:"The source repository"`
	Source          string `json:"source" enum:"built-from-source,package" example:"built-from-source"`
	BuiltAt         string `json:"built_at,omitempty" required:"false" example:"2026-12-16T21:04:00Z" doc:"RFC 3339 time of the build"`
	BuildID         string `json:"build_id,omitempty" required:"false" doc:"The build's ID (commit and inputs)"`
}

// CoreBuild is the installed core's identity. Programs set it at start-up
// (ParseBuildInfo of the stamp); the default is the Open5GS packages.
var CoreBuild = PackageBuildInfo("")

// PackageBuildInfo is the Open5GS packages' identity; version is the
// installed package version ("" when unknown).
func PackageBuildInfo(version string) BuildInfo {
	return BuildInfo{Name: "Open5GS", Upstream: "open5gs", UpstreamVersion: upstreamVersion(version), Version: version, Source: "package"}
}

var reVersion = regexp.MustCompile(`\d+\.\d+(\.\d+)?`)

func upstreamVersion(v string) string {
	return reVersion.FindString(v)
}

// ParseBuildInfo reads the source build's stamp (key=value lines written by
// install-open5gs.sh: source_name, source_repo, source_ref, version,
// build_id, built).
func ParseBuildInfo(stamp string) BuildInfo {
	b := BuildInfo{Upstream: "open5gs", Source: "built-from-source"}
	for _, l := range strings.Split(stamp, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		switch strings.TrimSpace(k) {
		case "source_name":
			b.Name = v
		case "source_repo":
			b.Repo = v
		case "source_ref":
			b.Commit = strings.ToLower(v)
		case "version":
			b.Version = v
		case "build_id":
			b.BuildID = v
		case "built":
			b.BuiltAt = v
		}
	}
	if b.Name == "" {
		b.Name = "Open5GS"
	}
	b.UpstreamVersion = upstreamVersion(b.Version)
	return b
}
