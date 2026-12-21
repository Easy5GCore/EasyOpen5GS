package provision

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/configengine"
	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/textmerge"
)

// Hand edits and the standby node of a high-availability pair.
//
// The owner's rule holds on both nodes: a hand edit to a live configuration
// file wins; renderings merge onto it, never replace it wholesale.
//
//   - Edits on the active node reach the standby. The active node records
//     every managed file twice, in its replicated database: its rendering
//     (the base) and the live file (hand edits included): component files in
//     the configuration history (deployments and the configuration watcher),
//     the others in core_file_bases (deployments and WatchLiveFiles). The
//     standby carries the active node's edits over onto its own rendering:
//     merge3(active's rendering, active's live file, this node's rendering).
//     Where both renderings agree (every file today: the floating addresses
//     are the pair's), the result is the active node's file exactly; a value
//     that genuinely differs between the nodes stays this node's own, also
//     where an edit on the active node touched it.
//   - Edits made by hand on the standby are kept too. The standby remembers
//     what its rendering last wrote to each file (node-local, in the state
//     directory: its database is a read-only replica) and merges its own
//     edits onto the pair's content: merge3(last written here, the live file
//     here, the pair's content). Where an edit here and a change of the pair
//     touch the same line, this node's line stays (the edit wins) and the
//     render says so. Such an edit exists only on this node: once the node is
//     active it is in its live files (and the active node's records), until
//     then the other node does not have it.

// pairRecord is what the active node recorded of one managed file, secrets
// filled in.
type pairRecord struct {
	base, live       string
	hasBase, hasLive bool
	// skip is why the record is not usable this run (the file is left as
	// it is): a deployment's rendering newer than the live state recorded
	// with it (the active node, or the replication, is between the two
	// records), or a secret the history refers to that the store lacks.
	skip string
}

// pairSource reads what the active node recorded of a managed file.
type pairSource interface {
	pairRecord(ctx context.Context, path string) (pairRecord, error)
}

// secretValues gives the values of named secrets (secretstore.Store).
type secretValues interface {
	GetMany(ctx context.Context, names []string) (map[string]string, error)
}

// dbPairSource reads the records from the replicated database: component
// files from the configuration history (history), the others from
// core_file_bases (bases).
type dbPairSource struct {
	history func(ctx context.Context, component, path string) (configengine.FileRecord, error)
	bases   fileBaseStore
	secrets secretValues
}

// historyOf reads the configuration history of db.
func historyOf(db configengine.RowQuerier) func(ctx context.Context, component, path string) (configengine.FileRecord, error) {
	return func(ctx context.Context, component, path string) (configengine.FileRecord, error) {
		return configengine.ReadFileRecord(ctx, db, component, path)
	}
}

func (s dbPairSource) pairRecord(ctx context.Context, path string) (pairRecord, error) {
	var r pairRecord
	if c := component(path); c != "" && s.history != nil {
		fr, err := s.history(ctx, c, path)
		if err != nil {
			return r, err
		}
		r = pairRecord{base: fr.Base, hasBase: fr.HasBase, live: fr.Live, hasLive: fr.HasLive}
		if fr.HasBase && fr.HasLive && fr.BaseID > fr.LiveID {
			r.skip = "the active node's deployment of this file is being recorded"
			return r, nil
		}
	} else if s.bases != nil {
		fr, ok, err := s.bases.load(ctx, path)
		if err != nil {
			return r, err
		}
		if ok {
			r.base, r.hasBase = fr.base, true
			if fr.liveSHA != "" {
				r.live, r.hasLive = fr.live, true
			}
		}
	}
	for _, c := range []*string{&r.base, &r.live} {
		names := configengine.Placeholders(*c)
		if len(names) == 0 {
			continue
		}
		if s.secrets == nil {
			r.skip = "the secret store is not available"
			return r, nil
		}
		vals, err := s.secrets.GetMany(ctx, names)
		if err != nil {
			return r, err
		}
		filled, err := configengine.FillPlaceholders(*c, vals)
		if err != nil {
			r.skip = err.Error()
			return r, nil
		}
		*c = filled
	}
	return r, nil
}

// standbyState is one standby rendering's view of the managed files.
type standbyState struct {
	// last is what the standby rendering last wrote to each file.
	last map[string]string
	// files is filled by the plan, per path.
	files map[string]*standbyFile
	// extra are the files decided outside the plan (the chrony settings).
	extra []string
	now   time.Time
}

// standbyFile is what the standby rendering decided for one file.
type standbyFile struct {
	// target is the pair's content (the active node's file carried over
	// onto this node's rendering): recorded as written when record is set.
	target string
	record bool
	// fromActive: target carries hand edits of the active node.
	fromActive bool
	// own: edits made by hand on this node are kept.
	own   bool
	notes []string
}

type standbyKey struct{}

func standbyOf(ctx context.Context) *standbyState {
	s, _ := ctx.Value(standbyKey{}).(*standbyState)
	return s
}

// standbyEdits sets f.Content to what the standby writes to one file (see
// the top of this file) and returns the outcome for the plan.
func (p *Provisioner) standbyEdits(ctx context.Context, sb *standbyState, f *core.File, live string, liveOK bool) (editOutcome, error) {
	rendered := f.Content
	sf := &standbyFile{}
	sb.files[f.Path] = sf
	rec := pairRecord{}
	if p.pair != nil {
		var err error
		if rec, err = p.pair.pairRecord(ctx, f.Path); err != nil {
			return editOutcome{}, fmt.Errorf("%s: the active node's record: %w", f.Path, err)
		}
	}
	if rec.skip != "" {
		sf.notes = append(sf.notes, fmt.Sprintf("%s left as it is this time: %s", f.Path, rec.skip))
		if liveOK {
			f.Content = live
		}
		return editOutcome{rendered: rendered}, nil
	}
	if !rec.hasLive && core.IsZoneFile(f.Path) && liveOK {
		// No record of the active node's zone: its serial as a deployment
		// would set it here.
		rendered = core.WithSerial(core.SetSerial(rendered, live), live, sb.now)
	}
	target, fromActive, notes := pairTarget(f.Path, rendered, rec)
	content, own, onotes := keepOwnEdits(f.Path, target, live, liveOK, sb.last[f.Path], hasKey(sb.last, f.Path))
	f.Content = content
	sf.target, sf.record, sf.fromActive, sf.own = target, true, fromActive, own
	sf.notes = append(append(sf.notes, notes...), onotes...)
	o := editOutcome{rendered: target}
	switch {
	case own:
		o.status = EditsKept
	case fromActive:
		o.status = EditsMerged
	}
	return o, nil
}

func hasKey(m map[string]string, k string) bool { _, ok := m[k]; return ok }

// pairTarget is the pair's content of one file on this node: the active
// node's live file (rec.live) carried over onto this node's rendering, i.e.
// merge3(the active node's rendering, its live file, this rendering). With
// no rendering recorded the active node's is taken to be this node's (they
// agree on every file today). Where an edit on the active node and a value
// of this node's own rendering touch the same line, this node's value stays.
// fromActive reports that the result carries hand edits of the active node.
func pairTarget(path, rendered string, rec pairRecord) (target string, fromActive bool, notes []string) {
	if !rec.hasLive {
		return rendered, false, nil
	}
	base, live, theirs := rendered, rec.live, rendered
	if rec.hasBase {
		base = rec.base
	}
	if core.IsZoneFile(path) {
		// The serial is not an edit: the active node's.
		base, theirs = core.SetSerial(base, live), core.SetSerial(theirs, live)
	}
	if live == base {
		return theirs, false, nil
	}
	merged, cs := textmerge.Merge3Detail(base, live, theirs, nil)
	if len(cs) > 0 {
		pick := make([]textmerge.Side, len(cs))
		var lines []string
		for i, c := range cs {
			pick[i] = textmerge.Theirs
			lines = append(lines, fmt.Sprint(c.Line))
		}
		merged, _ = textmerge.Merge3Detail(base, live, theirs, pick)
		notes = append(notes, fmt.Sprintf("%s: a hand edit on the active node touches this node's own values (near line %s): this node keeps its own values there",
			path, strings.Join(lines, ", ")))
	}
	return merged, merged != theirs, notes
}

// keepOwnEdits merges the edits made by hand on this node since its standby
// rendering last wrote the file (last) onto the pair's content (target):
// merge3(last, the live file, target). Without a record of the last write,
// or when the live file is the last write (or already the target), there
// are no edits here and the target is written. Where an edit here and the
// pair's change touch the same lines, this node's lines stay.
func keepOwnEdits(path, target, live string, liveOK bool, last string, lastOK bool) (content string, own bool, notes []string) {
	if !liveOK || !lastOK || live == last || live == target {
		return target, false, nil
	}
	merged, cs := textmerge.Merge3Detail(last, live, target, nil)
	note := fmt.Sprintf("%s keeps edits made by hand on this node (they are not on the active node)", path)
	if len(cs) > 0 {
		var lines []string
		for _, c := range cs {
			lines = append(lines, fmt.Sprint(c.Line))
		}
		note += fmt.Sprintf("; they overlap a change of the pair near line %s: this node's lines stay", strings.Join(lines, ", "))
	}
	return merged, true, []string{note}
}

// StandbyRecordName is the node-local record (in the state directory) of what
// the standby rendering last wrote to each managed file: the base of the
// merge that keeps edits made by hand on the standby. The API of an active
// node removes it: while a node is active its deployments write the files.
const StandbyRecordName = "ha-standby-files.json"

type standbyRecords struct {
	Files map[string]string `json:"files"`
}

func (p *Provisioner) standbyRecordPath() string { return filepath.Join(p.stateDir, StandbyRecordName) }

// loadStandbyRecords reads the record; a missing one is empty.
func loadStandbyRecords(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return map[string]string{}, err
	}
	var r standbyRecords
	if err := json.Unmarshal(b, &r); err != nil {
		return map[string]string{}, fmt.Errorf("%s: %w", path, err)
	}
	if r.Files == nil {
		r.Files = map[string]string{}
	}
	return r.Files, nil
}

// saveStandbyRecords writes the record atomically, readable by its owner
// only (the files may hold secrets).
func saveStandbyRecords(path string, files map[string]string) error {
	b, err := json.Marshal(standbyRecords{Files: files})
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveStandbyRecords forgets what the standby rendering wrote (the API of
// a node that is active: from now on its deployments write the files).
func RemoveStandbyRecords(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, StandbyRecordName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

var _ configengine.RowQuerier = (*sql.DB)(nil)
