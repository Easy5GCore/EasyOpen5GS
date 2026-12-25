package provision

// The names hand edits of the NF files need (core.LiveNames), for the DNS
// manifest: the NF files as the plan in force renders them against the
// files on disk, read through the agent (never written). Cached for half a
// minute; a file change seen by the configuration engine (FileChanged: a
// file-page apply or rollback, or an edit made over SSH) drops the cache
// and wakes the DNS manifest's long polls, so EasyDNS follows at once.

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

const liveNamesTTL = 30 * time.Second

type liveNamesCache struct {
	mu    sync.Mutex
	at    time.Time
	names []core.LiveName
}

// LiveNames returns the names the NF files on disk need beyond the plan's
// (nil before the first deployment, or when the files can't be read).
func (p *Provisioner) LiveNames(ctx context.Context) []core.LiveName {
	c := &p.live
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < liveNamesTTL {
		return c.names
	}
	st, ok, err := p.load(ctx)
	if err != nil || !ok || st.Applied == nil || !st.Deployed {
		return nil
	}
	files, err := core.Render(*st.Applied)
	if err != nil {
		return nil
	}
	rendered := core.NFFiles(files)
	live := map[string]string{}
	for path := range rendered {
		fi, err := p.agent.ReadFile(ctx, path)
		if err != nil {
			return nil // try again on the next read
		}
		if fi != nil && fi.Exists {
			live[path] = fi.Content
		}
	}
	c.names, c.at = core.LiveNames(rendered, live, core.Names(*st.Applied)), time.Now()
	return c.names
}

// nfFileChanged drops the cache and wakes the DNS manifest's long polls
// when an NF file changed.
func (p *Provisioner) nfFileChanged(path string) {
	if !strings.HasPrefix(path, configengine.Open5GSConfDir+"/") || !strings.HasSuffix(path, ".yaml") {
		return
	}
	p.live.mu.Lock()
	p.live.at = time.Time{}
	p.live.mu.Unlock()
	if p.onSave != nil {
		p.onSave()
	}
}
