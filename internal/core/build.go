package core

import "strings"

// BuildProfile is where the installed core build keeps what the rendered
// files point at. It is the one place those paths live: the templates take
// them from here, never from literals.
type BuildProfile struct {
	// FDExtDir is freeDiameter's extension directory (*.fdx).
	FDExtDir string
	// BinDir holds the open5gs-<nf>d binaries.
	BinDir string
	// PackagedReadiness: the build installs easyopen5gs-dns-ready.service
	// itself (the source build); the core then renders only the names it
	// waits for (DNSReadyNames).
	PackagedReadiness bool
}

// BuildStampPath is the source build's stamp (key=value lines).
const BuildStampPath = "/var/lib/easyopen5gs/open5gs-build"

// PackageBuild is the Open5GS Ubuntu packages' profile, the fallback when
// there is no build stamp.
var PackageBuild = BuildProfile{
	FDExtDir: "/usr/lib/x86_64-linux-gnu/freeDiameter",
	BinDir:   "/usr/bin",
}

// Build is the profile of the installed core. Programs set it at start-up
// from the build stamp (ParseBuildStamp); the default is PackageBuild.
var Build = PackageBuild

// ParseBuildStamp reads a build stamp (bin_dir, fd_ext_dir, ...): the
// source build's profile, with PackageBuild's values for missing keys.
func ParseBuildStamp(stamp string) BuildProfile {
	b := PackageBuild
	b.PackagedReadiness = true
	for _, l := range strings.Split(stamp, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		switch strings.TrimSpace(k) {
		case "bin_dir":
			if v != "" {
				b.BinDir = v
			}
		case "fd_ext_dir":
			if v != "" {
				b.FDExtDir = v
			}
		}
	}
	return b
}
