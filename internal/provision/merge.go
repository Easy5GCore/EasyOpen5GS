package provision

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
	"github.com/Easy5GCore/EasyOpen5GS/internal/textmerge"
)

// merge3 is textmerge.Merge3: ours is the live file with the admin's edits,
// theirs EasyOpen5GS's new rendering.
func merge3(base, ours, theirs string) (string, []string) {
	return textmerge.Merge3(base, ours, theirs)
}

// editOutcome is what a deployment does with one file the admin may have
// edited.
type editOutcome struct {
	status    string // "" (no admin edits involved), kept, merged, conflict, overwrite
	conflicts []string
	// rendered is the rendering (zone serial settled), recorded as the
	// base of the next merge.
	rendered string
	// notes are what the merge did about edits that are only comments or
	// whitespace (shown with the file in the review, and logged).
	notes []string
}

// mergeEdits keeps the admin's own edits of one file: when the live file
// differs from what the last core deployment wrote (its base revision),
// the admin's changes are merged into the new rendering. A file whose
// rendering didn't change keeps the admin's version as is. Overlapping
// changes are a conflict unless overwrite. f.Content becomes what the
// deployment writes. Zone files keep their SOA serial out of the merge and
// get a newer one when their content changes.
//
// adopted is the file as the plan in force renders it ("" for a file whose
// performance block the plan doesn't follow, or without a plan in force).
// When the live performance block is what the plan in force says, the plan
// adopted it (a hand edit it followed, see FileChanged): its lines count as
// rendered, so the base takes that block from adopted. A later plan change
// of those lines then merges cleanly, while the edits the plan did not adopt
// (a comment, another key) still differ from the base and are kept.
func (p *Provisioner) mergeEdits(ctx context.Context, f *core.File, live string, exists, overwrite bool, now time.Time, adopted string) (o editOutcome, err error) {
	zone := core.IsZoneFile(f.Path)
	c := component(f.Path)
	base, hasBase := "", false
	if exists && c != "" && p.engine != nil {
		b, ok, err := p.engine.LastBase(ctx, c, f.Path)
		if err != nil {
			return editOutcome{}, err
		}
		base, hasBase = b, ok
	} else if exists && c == "" {
		// A file without a component: the deployment's own record of it.
		// With none (the first deployment since this was added) the
		// rendering replaces the file, as before, and the base is
		// recorded from then on.
		b, ok, err := p.loadFileBase(ctx, f.Path)
		if err != nil {
			return editOutcome{}, err
		}
		base, hasBase = b, ok
	}
	if nf := perfNF(c, f.Path); hasBase && exists && adopted != "" && nf != "" {
		lp, e1 := core.ParsePerformance(nf, live)
		ap, e2 := core.ParsePerformance(nf, adopted)
		if e1 == nil && e2 == nil && reflect.DeepEqual(lp, ap) {
			base = core.WithPerformanceBlockOf(base, adopted, nf)
		}
	}
	ours := live // the live file as compared and merged
	if zone {
		// The serial is not an edit: the rendering, the base and the live
		// file are compared and merged with one serial (the live file's).
		if exists {
			f.Content = core.SetSerial(f.Content, live)
			base = core.SetSerial(base, live)
		}
	}
	o = editOutcome{rendered: f.Content}
	settle := func() { // runs last: the serial follows the final content
		if err != nil {
			return
		}
		if zone {
			f.Content = core.WithSerial(f.Content, live, now)
			o.rendered = core.SetSerial(o.rendered, f.Content)
		}
	}
	defer settle()
	if !exists || ours == f.Content || !hasBase || ours == base {
		return o, nil // no admin edits: the rendering replaces the file
	}
	switch {
	case overwrite:
		o.status = EditsOverwrite
	case f.Content == base:
		o.status = EditsKept
		f.Content = ours
	default:
		merged, conflicts := merge3(base, ours, f.Content)
		switch {
		case len(conflicts) == 0:
			o.status = EditsMerged
			f.Content = merged
		case textmerge.SameIgnoringComments(ours, f.Content):
			// Both sides hold the same settings: only comments or blank
			// lines differ (the same line added by hand and by a newer
			// rendering). The rendering's wording wins.
			o.status = EditsMerged
			o.notes = append(o.notes, "Your version of "+f.Path+" has the same settings as the new rendering and differs only in comments or blank lines: the new rendering's comments are used.")
		default:
			m, dropped, ok := textmerge.MergeKeepingComments(base, ours, f.Content)
			if !ok {
				o.status, o.conflicts = EditsConflict, conflicts
				break
			}
			o.status = EditsMerged
			f.Content = m
			if len(dropped) > 0 {
				o.notes = append(o.notes, "Your comments in "+f.Path+" could not stay where they were, because the line changed: "+strings.Join(dropped, " | "))
			}
		}
	}
	return o, nil
}
