package configengine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/textmerge"
)

// Stale drafts. A component draft records the sha256 of the live file it
// was started from (DraftFile.BaseRawSHA). When the live file changes under
// it (a core deployment renders it again, a rollback, an edit in a
// terminal), the draft is stale: applying it would quietly revert that
// change. The component page says so and offers Discard, or Rebase: the
// draft's edits merged onto the new live file with the three-way merge the
// core deployment uses for hand edits. The core review lists the open
// drafts and which of them its deployment makes stale.

// Rebase outcomes of one file.
const (
	RebaseRebased   = "rebased"    // the draft's edits now sit on the live file
	RebaseDropped   = "dropped"    // the live file already has the draft's edits: nothing left to apply
	RebaseNotNeeded = "not_needed" // the draft is not stale
	RebaseConflict  = "conflict"   // both changed the same lines; the draft is unchanged
	RebaseNoBase    = "no_base"    // the file the draft started from is not in the history
)

// RebasedFile is the outcome for one draft file.
type RebasedFile struct {
	Path      string   `json:"path"`
	Rel       string   `json:"rel"`
	Result    string   `json:"result" enum:"rebased,dropped,not_needed,conflict,no_base"`
	Conflicts []string `json:"conflicts,omitempty" required:"false" doc:"The overlapping places when result is conflict"`
}

// RebaseResult is the outcome of rebasing a draft.
type RebaseResult struct {
	// Applied is false when any file couldn't be rebased: then the draft
	// is left exactly as it was.
	Applied bool          `json:"applied" doc:"true when the draft was rebased; false: nothing changed (see each file's result)"`
	Files   []RebasedFile `json:"files"`
}

// ErrRebase: the draft could not be rebased (the result says why).
var ErrRebase = errors.New("the draft can't be rebased")

// draftStale reports whether a draft file was made against another version
// of the live file than the one now on disk.
func draftStale(df DraftFile, liveSHA string) bool { return df.BaseRawSHA != liveSHA }

// RebaseDraft brings a component's stale draft files (all of them, or only
// path) up to date with the live files: the draft's edits are merged onto
// each new live file. Either every stale file rebases cleanly and the draft
// is saved, or nothing changes and the result names the conflicts.
func (e *Engine) RebaseDraft(ctx context.Context, name, path string, userID uint64) (*RebaseResult, error) {
	c, err := e.Component(name)
	if err != nil {
		return nil, err
	}
	d, err := e.loadDraft(ctx, name)
	if err != nil {
		return nil, err
	}
	if d == nil || len(d.Files) == 0 {
		return nil, errors.New("there is no draft to rebase")
	}
	if path != "" {
		if _, ok := d.Files[path]; !ok {
			return nil, fmt.Errorf("%s has no draft", path)
		}
	}
	paths := make([]string, 0, len(d.Files))
	for p := range d.Files {
		if path == "" || p == path {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	res := &RebaseResult{Files: []RebasedFile{}}
	next := map[string]DraftFile{}
	drop := map[string]bool{}
	failed := false
	for _, p := range paths {
		df := d.Files[p]
		live, fi, err := e.readMasked(ctx, c, p)
		if err != nil {
			return nil, err
		}
		rf := RebasedFile{Path: p, Rel: e.rel(c, p)}
		switch {
		case !draftStale(df, fi.SHA256):
			rf.Result = RebaseNotNeeded
		case df.Delete:
			rf.Result, rf.Conflicts = RebaseConflict, []string{"the draft removes the file, which changed since the draft was made"}
		default:
			base, ok, err := e.baseContent(ctx, name, p, df.BaseRawSHA)
			if err != nil {
				return nil, err
			}
			if !ok {
				rf.Result = RebaseNoBase
				break
			}
			merged, conflicts := textmerge.Merge3(base, df.Content, live)
			switch {
			case len(conflicts) > 0:
				rf.Result, rf.Conflicts = RebaseConflict, conflicts
			case merged == live && fi.Exists:
				rf.Result = RebaseDropped
				drop[p] = true
			default:
				if err := checkPlaceholders(merged); err != nil {
					return nil, err
				}
				rf.Result = RebaseRebased
				next[p] = DraftFile{Content: merged, BaseRawSHA: fi.SHA256}
			}
		}
		if rf.Result == RebaseConflict || rf.Result == RebaseNoBase {
			failed = true
		}
		res.Files = append(res.Files, rf)
	}
	if failed {
		return res, ErrRebase
	}
	if len(next) == 0 && len(drop) == 0 {
		res.Applied = true
		return res, nil
	}
	for p, df := range next {
		d.Files[p] = df
	}
	for p := range drop {
		delete(d.Files, p)
	}
	if err := e.saveDraft(ctx, d, userID); err != nil {
		return nil, err
	}
	res.Applied = true
	return res, nil
}

// baseContent is the content (secrets as placeholders) the live file had
// when its sha256 was rawSHA, from the history ("" with ok for a file that
// didn't exist).
func (e *Engine) baseContent(ctx context.Context, component, path, rawSHA string) (string, bool, error) {
	if rawSHA == "" {
		return "", true, nil
	}
	var content string
	err := e.db.QueryRowContext(ctx, `SELECT content FROM config_revisions WHERE component = ? AND path = ? AND raw_sha256 = ? ORDER BY id DESC LIMIT 1`,
		component, path, rawSHA).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return content, true, nil
}

// OpenDraft is a component's unapplied draft.
type OpenDraft struct {
	Component string          `json:"component" example:"upf"`
	Title     string          `json:"title" example:"UPF"`
	UpdatedAt time.Time       `json:"updated_at"`
	Files     []OpenDraftFile `json:"files"`
}

// OpenDraftFile is one file of an open draft.
type OpenDraftFile struct {
	Path string `json:"path" example:"/etc/open5gs/upf.yaml"`
	Rel  string `json:"rel" example:"upf.yaml"`
	// Stale: the live file changed since the draft was made.
	Stale bool `json:"stale" doc:"The live file changed since the draft was made: applying the draft would revert that change; rebase or discard it"`
}

// OpenDrafts lists every component's unapplied draft with its stale files.
func (e *Engine) OpenDrafts(ctx context.Context) ([]OpenDraft, error) {
	out := []OpenDraft{}
	for _, c := range e.components {
		d, err := e.loadDraft(ctx, c.Name)
		if err != nil {
			return nil, err
		}
		if d == nil || len(d.Files) == 0 {
			continue
		}
		paths := make([]string, 0, len(d.Files))
		for p := range d.Files {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		st, err := e.agent.StatFiles(ctx, paths)
		if err != nil {
			return nil, err
		}
		sha := map[string]string{}
		for _, f := range st {
			sha[f.Path] = f.SHA256
		}
		od := OpenDraft{Component: c.Name, Title: c.Title, UpdatedAt: d.UpdatedAt}
		for _, p := range paths {
			od.Files = append(od.Files, OpenDraftFile{Path: p, Rel: e.rel(c, p), Stale: draftStale(d.Files[p], sha[p])})
		}
		out = append(out, od)
	}
	return out, nil
}
