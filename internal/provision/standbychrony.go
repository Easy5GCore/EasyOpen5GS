package provision

import (
	"context"
	"fmt"
	"strings"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// The chrony settings of an HA pair. chrony runs on both nodes (the standby
// keeps its clock in sync, and serves the NTP service address the moment it
// holds it), so the settings made on the active node's Chrony page reach the
// standby: its chrony.conf and EasyOpen5GS's two chrony files, which hold
// everything the Time view and the Chrony page add. The standby carries the
// active node's recorded live file over exactly as for the core plan's files
// (standbymerge.go): edits made by hand on the standby are kept. Other files
// under /etc/chrony stay each node's own (a node's Ubuntu pool file, files
// an admin added by hand). The NTP service file is part of the core plan.
var standbyChronyFiles = []string{chronyconf.MainFile, chronyconf.OwnConf, chronyconf.OwnSources}

// chronyComponent is the configuration component of the chrony files.
const chronyComponent = "chrony"

// isChronyFile reports whether path is one of the chrony component's files
// (chrony.conf, conf.d/*.conf, sources.d/*.sources).
func isChronyFile(path string) bool {
	rel, ok := strings.CutPrefix(path, "/etc/chrony/")
	if !ok || strings.Contains(rel, "/.") {
		return false
	}
	switch {
	case rel == "chrony.conf":
		return true
	case strings.HasPrefix(rel, "conf.d/") && strings.HasSuffix(rel, ".conf") && !strings.Contains(rel[len("conf.d/"):], "/"):
		return true
	case strings.HasPrefix(rel, "sources.d/") && strings.HasSuffix(rel, ".sources") && !strings.Contains(rel[len("sources.d/"):], "/"):
		return true
	}
	return false
}

// standbyChrony writes the active node's chrony settings onto this node
// (see standbyChronyFiles) and returns the paths written. A file the
// active node never recorded is left alone. They are written apart from
// the core plan's files: a setting this node's agent refuses (an NTS
// certificate the active node has and this one does not) leaves this
// node's chrony files as they are, reported, without stopping the rest
// of the standby rendering.
func (p *Provisioner) standbyChrony(ctx context.Context, sb *standbyState, rep *StandbyReport) ([]string, error) {
	if p.pair == nil {
		return nil, nil
	}
	stats, err := p.agent.StatFiles(ctx, standbyChronyFiles)
	if err != nil {
		return nil, err
	}
	var items []agentapi.FileWrite
	var paths []string
	for _, x := range stats {
		live, liveOK := "", false
		if x.Exists {
			f, err := p.agent.ReadFile(ctx, x.Path)
			if err != nil {
				return nil, err
			}
			live, liveOK = f.Content, true
		}
		// This node's own file is the "rendering": the active node's edits
		// carried over onto it are the active node's file, this node's
		// hand edits since the last write stay.
		f := core.File{Path: x.Path, Content: live, Mode: 0o644}
		if _, err := p.standbyEdits(ctx, sb, &f, live, liveOK); err != nil {
			return nil, err
		}
		sb.extra = append(sb.extra, x.Path)
		if liveOK && f.Content == live || !liveOK && f.Content == "" {
			continue
		}
		items = append(items, agentapi.FileWrite{Path: x.Path, Content: f.Content, Mode: 0o644, ExpectSHA256: x.SHA256, ExpectAbsent: !x.Exists})
		paths = append(paths, x.Path)
	}
	if len(items) == 0 {
		return nil, nil
	}
	if _, err := p.traced.WriteFiles(ctx, agentapi.FileWriteBatchRequest{Files: items}); err != nil {
		if agentapi.IsCode(err, "invalid") {
			for _, path := range paths {
				if sf := sb.files[path]; sf != nil {
					sf.record = false
				}
			}
			rep.add("the active node's chrony settings are not applied on this node: %v", err)
			return nil, nil
		}
		return nil, fmt.Errorf("chrony settings: %w", err)
	}
	rep.add("chrony settings of the active node written: %s", strings.Join(paths, ", "))
	return paths, nil
}
