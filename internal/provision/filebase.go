package provision

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// Files that belong to no configuration component (systemd network files,
// drop-ins, ...) have no revision history to take the merge base from. The
// deployment records what it wrote of each in core_file_bases, so the next
// one tells the administrator's hand edits from its own rendering.
//
// With the base the row keeps the file's live content (live_content,
// live_sha256): what the deployment wrote (the rendering with the
// administrator's edits merged in) and, on the active node of a
// high-availability pair, what the file holds since (WatchLiveFiles). The
// standby node carries the active node's edits over from it.

// fileRecord is one core_file_bases row.
type fileRecord struct {
	base string
	// live is the file's live content when liveSHA is set ("" sha: no
	// live content recorded).
	live, liveSHA string
}

// fileBaseStore keeps the bases (core_file_bases).
type fileBaseStore interface {
	load(ctx context.Context, path string) (fileRecord, bool, error)
	// save writes the base and the live content together.
	save(ctx context.Context, path string, r fileRecord) error
	delete(ctx context.Context, path string) error
	// lives lists the paths and the sha256 of their recorded live content.
	lives(ctx context.Context) (map[string]string, error)
	// updateLive records a file's live content when the recorded sha256 is
	// still expect, and reports whether it did.
	updateLive(ctx context.Context, path, live, liveSHA, expect string) (bool, error)
}

type sqlFileBases struct{ db *sql.DB }

// noLiveColumns reports a database whose core_file_bases has no live
// columns yet: the standby of a pair upgraded before its active node (the
// schema comes from the active node). Only the base is read then.
func noLiveColumns(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Unknown column")
}

func (s sqlFileBases) load(ctx context.Context, path string) (fileRecord, bool, error) {
	var r fileRecord
	var live sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT content, live_content, live_sha256 FROM core_file_bases WHERE path = ?`, path).Scan(&r.base, &live, &r.liveSHA)
	if noLiveColumns(err) {
		err = s.db.QueryRowContext(ctx, `SELECT content FROM core_file_bases WHERE path = ?`, path).Scan(&r.base)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return fileRecord{}, false, nil
	}
	if err != nil {
		return fileRecord{}, false, err
	}
	if !live.Valid {
		r.liveSHA = ""
	}
	r.live = live.String
	return r, true, nil
}

func (s sqlFileBases) save(ctx context.Context, path string, r fileRecord) error {
	var live any
	if r.liveSHA != "" {
		live = r.live
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO core_file_bases (path, content, live_content, live_sha256) VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE content = VALUES(content), live_content = VALUES(live_content), live_sha256 = VALUES(live_sha256)`,
		path, r.base, live, r.liveSHA)
	return err
}

func (s sqlFileBases) delete(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM core_file_bases WHERE path = ?`, path)
	return err
}

func (s sqlFileBases) lives(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT path, live_sha256 FROM core_file_bases`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, sha string
		if err := rows.Scan(&p, &sha); err != nil {
			return nil, err
		}
		out[p] = sha
	}
	return out, rows.Err()
}

func (s sqlFileBases) updateLive(ctx context.Context, path, live, liveSHA, expect string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE core_file_bases SET live_content = ?, live_sha256 = ? WHERE path = ? AND live_sha256 = ?`,
		live, liveSHA, path, expect)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (p *Provisioner) loadFileBase(ctx context.Context, path string) (string, bool, error) {
	if p.fileBases == nil {
		return "", false, nil
	}
	r, ok, err := p.fileBases.load(ctx, path)
	return r.base, ok, err
}

// fileBase is a recorded row as it was before a deployment.
type fileBase struct {
	rec fileRecord
	ok  bool
}

// restoreFileBase puts back a row as it was before a deployment (a
// deployment that rolled back): the earlier base and live content, or no row.
func (p *Provisioner) restoreFileBase(ctx context.Context, path string, old fileBase) error {
	if p.fileBases == nil {
		return nil
	}
	if old.ok {
		return p.fileBases.save(ctx, path, old.rec)
	}
	return p.fileBases.delete(ctx, path)
}

// recordFileBase records the rendering as the base of a file without a
// component (the file written keeps the admin's edits merged into it; the
// rendering is what the next merge starts from), and the file as written
// (f.Content, with the sha256 the agent reported) as its live content. prev
// collects the earlier row so a rollback can put it back.
func (p *Provisioner) recordFileBase(ctx context.Context, pl *plan, f core.File, liveSHA string, prev map[string]fileBase) {
	if component(f.Path) != "" || p.fileBases == nil {
		return
	}
	rendered, ok := pl.rendered[f.Path]
	if !ok {
		rendered = f.Content
	}
	if _, seen := prev[f.Path]; !seen {
		r, has, _ := p.fileBases.load(ctx, f.Path)
		prev[f.Path] = fileBase{r, has}
	}
	rec := fileRecord{base: rendered}
	if liveSHA != "" {
		rec.live, rec.liveSHA = f.Content, liveSHA
	}
	if err := p.fileBases.save(ctx, f.Path, rec); err != nil {
		p.log.Warn("core: record the base of "+f.Path, "err", err)
	}
}

// RecordLiveFiles records the live content of every managed file without a
// component whose content changed since it was last recorded (a hand edit
// on the active node of a pair). A file that is missing keeps its last
// record. It returns the paths it recorded. A deployment that records the
// same row meanwhile wins (the update expects the sha256 it read).
func (p *Provisioner) RecordLiveFiles(ctx context.Context) ([]string, error) {
	if p.fileBases == nil {
		return nil, nil
	}
	known, err := p.fileBases.lives(ctx)
	if err != nil || len(known) == 0 {
		return nil, err
	}
	paths := make([]string, 0, len(known))
	for path := range known {
		paths = append(paths, path)
	}
	stats, err := p.agent.StatFiles(ctx, paths)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, x := range stats {
		if !x.Exists || x.SHA256 == known[x.Path] {
			continue
		}
		fi, err := p.agent.ReadFile(ctx, x.Path)
		if err != nil {
			return out, err
		}
		if !fi.Exists || fi.SHA256 == known[x.Path] {
			continue
		}
		ok, err := p.fileBases.updateLive(ctx, x.Path, fi.Content, fi.SHA256, known[x.Path])
		if err != nil {
			return out, err
		}
		if ok {
			out = append(out, x.Path)
		}
	}
	return out, nil
}

// WatchLiveFiles runs RecordLiveFiles every interval until ctx is done (the
// API of the active node of a pair, beside the configuration watcher that
// records the component files' edits).
func (p *Provisioner) WatchLiveFiles(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	failing := ""
	for {
		paths, err := p.RecordLiveFiles(ctx)
		switch {
		case err != nil && ctx.Err() == nil && err.Error() != failing:
			failing = err.Error()
			p.log.Warn("high availability: recording the live managed files", "err", err)
		case err == nil:
			if failing != "" {
				p.log.Info("high availability: recording the live managed files works again")
			}
			failing = ""
		}
		for _, path := range paths {
			p.log.Info("high availability: recorded a change of a managed file for the standby node", "path", path)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
