package provision

import (
	"context"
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
}

// mergeEdits keeps the admin's own edits of one file: when the live file
// differs from what the last core deployment wrote (its base revision),
// the admin's changes are merged into the new rendering. A file whose
// rendering didn't change keeps the admin's version as is. Overlapping
// changes are a conflict unless overwrite. f.Content becomes what the
// deployment writes. Zone files keep their SOA serial out of the merge and
// get a newer one when their content changes.
func (p *Provisioner) mergeEdits(ctx context.Context, f *core.File, live string, exists, overwrite bool, now time.Time) (o editOutcome, err error) {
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
		if len(conflicts) > 0 {
			o.status, o.conflicts = EditsConflict, conflicts
		} else {
			o.status = EditsMerged
			f.Content = merged
		}
	}
	return o, nil
}
