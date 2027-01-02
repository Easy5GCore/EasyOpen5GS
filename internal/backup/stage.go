package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/backupfmt"
)

// StageTTL is how long a verified backup waits for its restore.
const StageTTL = 30 * time.Minute

// stage is a verified full backup waiting to be restored: its files in a
// spool (encrypted to a key in memory), with their archive metadata.
type stage struct {
	id      string
	sp      *spool
	m       backupfmt.Manifest
	entries []stagedEntry
	expires time.Time
	upload  string
	name    string

	// maskKey keys the hashes that stand in for secrets in a mock restore
	// (items.go): made for this stage, held in memory only.
	maskKey []byte
	// itemsMu guards items, built on the first request.
	itemsMu sync.Mutex
	items   *itemSet
}

type stagedEntry struct {
	name  string
	dir   bool
	mode  int64
	uid   int
	gid   int
	uname string
	gname string
	mtime time.Time
}

func (e *Engine) expireStages() {
	e.stagesMu.Lock()
	defer e.stagesMu.Unlock()
	for id, st := range e.stages {
		if time.Now().After(st.expires) {
			_ = st.sp.remove()
			delete(e.stages, id)
		}
	}
}

func (e *Engine) getStage(id string) (*stage, error) {
	e.expireStages()
	e.stagesMu.Lock()
	defer e.stagesMu.Unlock()
	st, ok := e.stages[id]
	if !ok {
		return nil, fmt.Errorf("%w: the verified backup expired (after %s) or the agent restarted: open the backup again", ErrNotFound, StageTTL)
	}
	return st, nil
}

// DiscardStage forgets a verified backup that won't be restored (the
// preview was closed), with the upload it came from.
func (e *Engine) DiscardStage(id string) error {
	e.stagesMu.Lock()
	st, ok := e.stages[id]
	e.stagesMu.Unlock()
	if !ok {
		return fmt.Errorf("%w: no verified backup %q", ErrNotFound, id)
	}
	e.dropStage(id)
	if st.upload != "" {
		_ = e.DeleteUpload(st.upload)
	}
	return nil
}

// uploadTTL is how long an uploaded backup that no verified backup uses
// is kept (a wrong passphrase can be retried in the meantime).
const uploadTTL = 2 * time.Hour

// Sweep removes expired verified backups and old uploads.
func (e *Engine) Sweep() {
	e.expireStages()
	e.stagesMu.Lock()
	inUse := map[string]bool{}
	for _, st := range e.stages {
		if st.upload != "" {
			inUse[st.upload+".upload"] = true
		}
	}
	e.stagesMu.Unlock()
	ents, _ := os.ReadDir(e.dir("uploads"))
	for _, x := range ents {
		if fi, err := x.Info(); err == nil && !inUse[x.Name()] && time.Since(fi.ModTime()) > uploadTTL {
			_ = os.Remove(filepath.Join(e.dir("uploads"), x.Name()))
		}
	}
}

// RunSweeper calls Sweep every interval until ctx ends.
func (e *Engine) RunSweeper(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Sweep()
		}
	}
}

func (e *Engine) dropStage(id string) {
	e.stagesMu.Lock()
	defer e.stagesMu.Unlock()
	if st, ok := e.stages[id]; ok {
		_ = st.sp.remove()
		delete(e.stages, id)
	}
}

// Inspect decrypts a full backup (an upload or a stored one), verifies
// every checksum and stages it for a restore. Nothing on the host changes.
func (e *Engine) Inspect(ctx context.Context, upload, name, passphrase string) (*agentapi.BackupInspection, error) {
	if passphrase == "" {
		return nil, fmt.Errorf("%w: enter the backup's passphrase or age identity", ErrInvalid)
	}
	f, err := e.Open(name, upload)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil {
		need := fi.Size()*8 + 256<<20
		if free, err := freeBytes(e.Dir); err == nil && free < need {
			return nil, fmt.Errorf("not enough free space in %s to verify this backup: about %s needed, %s free", e.Dir, fmtBytes(need), fmtBytes(free))
		}
	}
	e.expireStages()
	r, err := backupfmt.Open(f, passphrase)
	if err != nil {
		return nil, err
	}
	m := r.Manifest()
	if m.Kind != backupfmt.KindFull {
		return nil, fmt.Errorf("%w: this is a subscriber backup, not a full backup", ErrInvalid)
	}
	id := randomID()
	sp, err := newSpool(e.dir("staging/" + id))
	if err != nil {
		return nil, err
	}
	st := &stage{id: id, sp: sp, m: m, upload: upload, name: name, maskKey: newMaskKey()}
	ok := false
	defer func() {
		if !ok {
			_ = sp.remove()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		en, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		h := en.Header
		se := stagedEntry{name: strings.TrimSuffix(h.Name, "/"), dir: h.Typeflag == '5', mode: h.Mode, uid: h.Uid, gid: h.Gid,
			uname: h.Uname, gname: h.Gname, mtime: h.ModTime}
		if !se.dir {
			if _, err := sp.put(se.name, en.Body); err != nil {
				return nil, err
			}
		}
		st.entries = append(st.entries, se)
	}
	for _, it := range m.Contents {
		switch it.Type {
		case "database", "sqlite", "key":
			if !sp.has(it.Path) {
				return nil, fmt.Errorf("%w: %s is listed in the manifest but missing", backupfmt.ErrChecksum, it.Path)
			}
		}
	}
	st.expires = time.Now().Add(StageTTL)
	e.stagesMu.Lock()
	if e.stages == nil {
		e.stages = map[string]*stage{}
	}
	e.stages[id] = st
	e.stagesMu.Unlock()
	ok = true
	changes, fileWarn := e.changes(ctx, st)
	return &agentapi.BackupInspection{Stage: id, Expires: st.expires, Manifest: m, Host: e.hostCheck(m.Host), Version: e.Version,
		Changes: changes, Warnings: append(e.warnings(m), fileWarn...)}, nil
}

// countLabels name the counts a restore preview compares, in order.
var countLabels = []struct{ key, label string }{
	{"subscribers", "Subscribers (MongoDB)"},
	{"profiles", "Subscriber profiles (MongoDB)"},
	{"users", "Users"},
	{"api_tokens", "API tokens"},
	{"suci_keys", "SUCI home-network keys"},
	{"secrets", "Secrets in the secret store"},
	{"plan_versions", "Core plan versions"},
	{"audit_entries", "Audit log entries"},
}

// changes works out what restoring st does to this host: the counts in
// the backup against the host's, and the files it adds or replaces.
func (e *Engine) changes(ctx context.Context, st *stage) (agentapi.BackupChanges, []string) {
	out := agentapi.BackupChanges{Counts: []agentapi.BackupCount{}, Paths: []string{}, Restart: []string{}, HostBuild: e.open5gsBuild()}
	if st.m.Host != nil {
		out.BackupBuild = st.m.Host.Open5GSBuild
	}
	here := e.HostCounts(ctx)
	for _, c := range countLabels {
		b, okB := st.m.Counts[c.key]
		h, okH := here[c.key]
		if !okB && !okH {
			continue
		}
		if !okB {
			b = -1
		}
		if !okH {
			h = -1
		}
		out.Counts = append(out.Counts, agentapi.BackupCount{Key: c.key, Label: c.label, Backup: b, Host: h})
	}
	fc, warn, err := e.restoreFiles(st, false)
	if err != nil {
		warn = append(warn, "The files the restore would change couldn't be worked out: "+err.Error())
	}
	out.FilesAdded, out.FilesChanged, out.FilesUnchanged, out.FilesKept, out.FilesRemoved = fc.Added, fc.Changed, fc.Unchanged, fc.Kept, fc.Removed
	if fc.Paths != nil {
		out.Paths = fc.Paths
	}
	if fc.Units != nil {
		out.Restart = fc.Units
	}
	return out, warn
}

// hostCheck compares the backup's host with this one.
func (e *Engine) hostCheck(src *backupfmt.HostFacts) agentapi.BackupHostCheck {
	here := e.hostFacts()
	out := agentapi.BackupHostCheck{Hostname: here.Hostname, Missing: []string{}}
	if src == nil {
		return out
	}
	out.SameHostname = src.Hostname == here.Hostname
	out.SameMachine = src.MachineID != "" && src.MachineID == here.MachineID
	have := map[string]bool{}
	for _, i := range here.Interfaces {
		for _, a := range i.Addresses {
			have[strings.Split(a, "/")[0]] = true
		}
	}
	for _, i := range src.Interfaces {
		for _, a := range i.Addresses {
			if ip := strings.Split(a, "/")[0]; !have[ip] && !slices.Contains(out.Missing, ip) {
				out.Missing = append(out.Missing, ip)
			}
		}
	}
	out.SameAddresses = len(out.Missing) == 0
	return out
}

// warnings are what the operator should know before restoring m here.
func (e *Engine) warnings(m backupfmt.Manifest) []string {
	w := []string{}
	if e.open5gsBuild() == "" {
		w = append(w, "The core software is not installed on this host (no build stamp in "+buildStamp+"): run install.sh from the EasyOpen5GS release first. The restore is refused until then.")
	} else if m.Host != nil && m.Host.Open5GSBuild != "" && m.Host.Open5GSBuild != e.open5gsBuild() {
		w = append(w, fmt.Sprintf("The backup's host ran core build %s; this host runs %s. The restored plan is rendered for this host's build when it is redeployed.", m.Host.Open5GSBuild, e.open5gsBuild()))
	}
	if m.EasyOpen5GSVersion != e.Version {
		w = append(w, fmt.Sprintf("Made by EasyOpen5GS %s; this host runs %s. The restored database is brought up to this version when easyopen5gs-api starts; a backup from a newer version may not work on an older one.",
			m.EasyOpen5GSVersion, e.Version))
	}
	hc := e.hostCheck(m.Host)
	if m.Host != nil && !hc.SameMachine {
		w = append(w, fmt.Sprintf("Made on %s, another machine. The network settings in the backup are not applied: if they differ from this host's they wait on the Network page. A core plan that uses addresses this host lacks fails to deploy until they are fixed.", m.Hostname))
	}
	if !hc.SameAddresses {
		w = append(w, "Addresses the backup's host had are missing here: "+strings.Join(hc.Missing, ", ")+".")
	}
	if !m.Options.IncludeHistory {
		w = append(w, "Job logs and Overview trends were not included: after the restore the job list keeps its entries without their logs, and trends start again.")
	}
	w = append(w, m.Notes...)
	return w
}
