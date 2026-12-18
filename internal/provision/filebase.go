package provision

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Easy5GCore/EasyOpen5GS/internal/core"
)

// Files that belong to no configuration component (systemd network files,
// drop-ins, ...) have no revision history to take the merge base from. The
// deployment records what it wrote of each in core_file_bases, so the next
// one tells the administrator's hand edits from its own rendering.

// fileBaseStore keeps the bases (core_file_bases).
type fileBaseStore interface {
	load(ctx context.Context, path string) (string, bool, error)
	save(ctx context.Context, path, content string) error
	delete(ctx context.Context, path string) error
}

type sqlFileBases struct{ db *sql.DB }

func (s sqlFileBases) load(ctx context.Context, path string) (string, bool, error) {
	var c string
	err := s.db.QueryRowContext(ctx, `SELECT content FROM core_file_bases WHERE path = ?`, path).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return c, err == nil, err
}

func (s sqlFileBases) save(ctx context.Context, path, content string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO core_file_bases (path, content) VALUES (?, ?) ON DUPLICATE KEY UPDATE content = VALUES(content)`, path, content)
	return err
}

func (s sqlFileBases) delete(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM core_file_bases WHERE path = ?`, path)
	return err
}

func (p *Provisioner) loadFileBase(ctx context.Context, path string) (string, bool, error) {
	if p.fileBases == nil {
		return "", false, nil
	}
	return p.fileBases.load(ctx, path)
}

func (p *Provisioner) saveFileBase(ctx context.Context, path, content string) error {
	if p.fileBases == nil {
		return nil
	}
	return p.fileBases.save(ctx, path, content)
}

// deleteFileBase forgets the base of path (a deployment that rolled back
// the first write of the file).
func (p *Provisioner) deleteFileBase(ctx context.Context, path string) error {
	if p.fileBases == nil {
		return nil
	}
	return p.fileBases.delete(ctx, path)
}

// fileBase is a recorded base as it was before a deployment.
type fileBase struct {
	content string
	ok      bool
}

// recordFileBase records the rendering as the base of a file without a
// component (the file written keeps the admin's edits merged into it; the
// rendering is what the next merge starts from). prev collects the earlier
// base so a rollback can put it back.
func (p *Provisioner) recordFileBase(ctx context.Context, pl *plan, f core.File, prev map[string]fileBase) {
	if component(f.Path) != "" || p.fileBases == nil {
		return
	}
	rendered, ok := pl.rendered[f.Path]
	if !ok {
		rendered = f.Content
	}
	if _, seen := prev[f.Path]; !seen {
		c, has, _ := p.loadFileBase(ctx, f.Path)
		prev[f.Path] = fileBase{c, has}
	}
	if err := p.saveFileBase(ctx, f.Path, rendered); err != nil {
		p.log.Warn("core: record the base of "+f.Path, "err", err)
	}
}
