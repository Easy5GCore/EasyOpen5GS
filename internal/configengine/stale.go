package configengine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/textmerge"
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
				next[p] = DraftFile{Content: merged, BaseRawSHA: fi.SHA256, Merged: true}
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
		d, _, err := e.syncDraft(ctx, c, nil, false)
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

// DraftConflict is one place where the draft and the live file changed the
// same line differently. The admin answers each: keep the live line (the
// hand edit, the default) or use their own.
type DraftConflict struct {
	Index int    `json:"index" doc:"Position of the conflict in the file (the answers are given in this order)"`
	Line  int    `json:"line" doc:"Line of the version the draft started from; 0 when the whole file conflicts"`
	Mine  string `json:"mine" doc:"The draft's version of the place"`
	Live  string `json:"live" doc:"The live file's version of the place (the default answer)"`
	// Answer is the given answer (live or mine), empty while unanswered.
	Answer string `json:"answer,omitempty" required:"false" doc:"The answer this review used: live or mine; empty when the place is still unanswered"`
}

// Answers to a draft conflict (Resolutions).
const (
	ResolveLive = "live" // keep the live (hand-edited) text
	ResolveMine = "mine" // use the draft's text
)

// Resolutions are the admin's answers to the conflicts of a draft: per file
// path, one answer per conflict in order ("live", "mine"; "" is unanswered).
type Resolutions map[string][]string

func (r Resolutions) sides(path string) ([]textmerge.Side, error) {
	var out []textmerge.Side
	for _, a := range r[path] {
		switch a {
		case "":
			out = append(out, textmerge.Unset)
		case ResolveLive:
			out = append(out, textmerge.Theirs)
		case ResolveMine:
			out = append(out, textmerge.Ours)
		default:
			return nil, fmt.Errorf("%s: unknown answer %q (use %q or %q)", path, a, ResolveLive, ResolveMine)
		}
	}
	return out, nil
}

// syncDraft makes a component's draft follow its live files: a draft file
// made against an older version of the live file (a hand edit, a core
// deployment) is merged onto the live file with the line-precise three-way
// merge and saved with the new base, so applying it never writes back the
// old content of a change made outside the draft. Where both changed the
// same line differently, the file stays as it was and its conflicts are
// returned; answers in res settle them: the returned draft shows the
// merged file, and persistResolved saves it. It returns nil without a draft.
func (e *Engine) syncDraft(ctx context.Context, c Component, res Resolutions, persistResolved bool) (*Draft, map[string][]DraftConflict, error) {
	e.draftMu.Lock()
	defer e.draftMu.Unlock()
	saved, err := e.loadDraft(ctx, c.Name)
	if err != nil || saved == nil || len(saved.Files) == 0 {
		return saved, nil, err
	}
	paths := make([]string, 0, len(saved.Files))
	for p := range saved.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	st, err := e.agent.StatFiles(ctx, paths)
	if err != nil {
		return nil, nil, err
	}
	sha := map[string]string{}
	for _, f := range st {
		sha[f.Path] = f.SHA256
	}
	view := &Draft{Component: saved.Component, Files: map[string]DraftFile{}, UpdatedAt: saved.UpdatedAt, UpdatedBy: saved.UpdatedBy}
	for p, df := range saved.Files {
		view.Files[p] = df
	}
	conflicts := map[string][]DraftConflict{}
	changed := false
	for _, p := range paths {
		df := saved.Files[p]
		if !draftStale(df, sha[p]) {
			continue
		}
		live, fi, err := e.readMasked(ctx, c, p)
		if err != nil {
			return nil, nil, err
		}
		picks, err := res.sides(p)
		if err != nil {
			return nil, nil, err
		}
		answered := func(n int) bool { // every one of n conflicts has an answer
			if len(picks) < n {
				return false
			}
			for _, s := range picks[:n] {
				if s == textmerge.Unset {
					return false
				}
			}
			return true
		}
		// settle stores the file's new state; resolved: it follows answers.
		settle := func(nf DraftFile, drop, resolved bool) {
			if drop {
				delete(view.Files, p)
			} else {
				view.Files[p] = nf
			}
			if !resolved || persistResolved {
				if drop {
					delete(saved.Files, p)
				} else {
					saved.Files[p] = nf
				}
				changed = true
			}
		}
		whole := func(why string) error { // the file can't be merged line by line
			item := DraftConflict{Mine: why, Live: "the file as it is on disk now"}
			if !answered(1) {
				conflicts[p] = []DraftConflict{item}
				return nil
			}
			item.Answer = answerName(picks[0])
			conflicts[p] = []DraftConflict{item}
			if picks[0] == textmerge.Theirs {
				settle(DraftFile{}, true, true)
			} else {
				nf := df
				nf.BaseRawSHA, nf.Merged = fi.SHA256, true
				settle(nf, false, true)
			}
			return nil
		}
		if df.Delete {
			if err := whole("remove the file"); err != nil {
				return nil, nil, err
			}
			continue
		}
		base, ok, err := e.baseContent(ctx, c.Name, p, df.BaseRawSHA)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			if err := whole("your whole draft of the file (the version it started from is no longer in the history)"); err != nil {
				return nil, nil, err
			}
			continue
		}
		merged, cs := textmerge.Merge3Detail(base, df.Content, live, picks)
		if len(cs) > 0 && !answered(len(cs)) {
			for i, x := range cs {
				item := DraftConflict{Index: i, Line: x.Line, Mine: strings.Join(x.Ours, ""), Live: strings.Join(x.Theirs, "")}
				if i < len(picks) {
					item.Answer = answerName(picks[i])
				}
				conflicts[p] = append(conflicts[p], item)
			}
			continue
		}
		for i, x := range cs {
			conflicts[p] = append(conflicts[p], DraftConflict{Index: i, Line: x.Line, Mine: strings.Join(x.Ours, ""), Live: strings.Join(x.Theirs, ""), Answer: answerName(picks[i])})
		}
		if err := checkPlaceholders(merged); err != nil {
			return nil, nil, err
		}
		if merged == live && fi.Exists {
			settle(DraftFile{}, true, len(cs) > 0) // the live file already has the draft's edits
			continue
		}
		settle(DraftFile{Content: merged, BaseRawSHA: fi.SHA256, Merged: true}, false, len(cs) > 0)
	}
	if changed {
		by := uint64(0)
		if saved.UpdatedBy != nil {
			by = *saved.UpdatedBy
		}
		if err := e.saveDraft(ctx, saved, by); err != nil {
			return nil, nil, err
		}
	}
	return view, conflicts, nil
}

func answerName(s textmerge.Side) string {
	switch s {
	case textmerge.Theirs:
		return ResolveLive
	case textmerge.Ours:
		return ResolveMine
	}
	return ""
}
