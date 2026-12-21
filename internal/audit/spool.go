package audit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// The spool keeps audit entries written where the audit table cannot be:
// an HA standby, whose MariaDB is a read-only replica (the Leave the pair
// dialog on its standby page), and the root CLI. The next API start that
// can write the table imports them (with the time they happened) and
// removes the file. Every spooled entry also goes to the journal at once.

// SpoolName is the spool's file name in the API's state directory.
const SpoolName = "audit-spool.jsonl"

// SpoolPath is the spool in stateDir.
func SpoolPath(stateDir string) string { return filepath.Join(stateDir, SpoolName) }

// spooled is one line of the spool.
type spooled struct {
	At    time.Time `json:"at"`
	Entry Entry     `json:"entry"`
}

// AppendSpool appends e (details redacted) to the spool at path, created
// 0640 and owned like its directory (the API's), so the API can import it
// when root wrote it.
func AppendSpool(path string, at time.Time, e Entry) error {
	if e.Details != nil {
		d, _ := Redact(e.Details).(map[string]any)
		e.Details = d
	}
	b, err := json.Marshal(spooled{At: at.UTC(), Entry: e})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o640)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(filepath.Dir(path)); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 {
			_ = f.Chown(int(st.Uid), int(st.Gid))
		}
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// ImportSpool writes the spooled entries into the audit log, each with
// details.at (when it happened) and details.spooled, then removes the spool.
// A line that does not parse is skipped. Entries written before a failure
// stay written; the spool then stays for the next start.
func (l *Logger) ImportSpool(ctx context.Context, path string) (int, error) {
	return ImportSpool(ctx, path, l.Write)
}

// ImportSpool is Logger.ImportSpool with the writer given.
func ImportSpool(ctx context.Context, path string, write func(context.Context, Entry) error) (int, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var rest [][]byte
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var s spooled
		if json.Unmarshal(line, &s) != nil || s.Entry.Action == "" {
			continue
		}
		if s.Entry.Details == nil {
			s.Entry.Details = map[string]any{}
		}
		s.Entry.Details["at"] = s.At.Format(time.RFC3339)
		s.Entry.Details["spooled"] = true
		if err := write(ctx, s.Entry); err != nil {
			rest = append(rest, append([]byte(nil), line...))
			for sc.Scan() {
				rest = append(rest, append([]byte(nil), sc.Bytes()...))
			}
			_ = os.WriteFile(path, append(bytes.Join(rest, []byte("\n")), '\n'), 0o640)
			return n, fmt.Errorf("audit spool: %w", err)
		}
		n++
	}
	return n, os.Remove(path)
}
