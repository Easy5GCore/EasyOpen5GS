package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/backup"
	"github.com/Easy5GCore/EasyOpen5GS/internal/backupfmt"
	"github.com/Easy5GCore/EasyOpen5GS/internal/jobs"
)

// Full backups and restores (ADR-0032). The root agent does the work: it
// alone reads the databases (MariaDB and MongoDB), the configuration and
// state directories and the encryption key. easyopen5gs-api starts it,
// reports progress and, after a restore, redeploys the restored core plan
// through the normal path (render, validate, apply; SUCI key files are
// written again from the secret store).

const backupSettingsName = "backup.settings"

// BackupSettings are the backup page's settings.
type BackupSettings struct {
	KeepFull      int `json:"keep_full" minimum:"0" maximum:"100" doc:"Full backups kept on this host; older ones are deleted when a new one is made (0 keeps all). Safety copies made before a restore are kept apart: the last two."`
	UploadLimitMB int `json:"upload_limit_mb" minimum:"16" maximum:"262144" doc:"Largest backup file that may be uploaded for a restore, in MB"`
}

func defaultBackupSettings() BackupSettings {
	return BackupSettings{KeepFull: 5, UploadLimitMB: 2048}
}

func (s *Server) backupSettings(ctx context.Context) (BackupSettings, error) {
	out := defaultBackupSettings()
	if s.d.DB == nil {
		return out, nil
	}
	var raw string
	err := s.d.DB.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = ?`, backupSettingsName).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return defaultBackupSettings(), nil
	}
	return out, nil
}

func (s *Server) uploadLimit(ctx context.Context) int64 {
	set, _ := s.backupSettings(ctx)
	return int64(set.UploadLimitMB) << 20
}

// backupErr maps the agent's backup errors.
func (s *Server) backupErr(err error) error {
	var re *agentapi.RemoteError
	if errors.As(err, &re) {
		switch re.Code {
		case "passphrase", "invalid":
			return huma.Error422UnprocessableEntity(re.Msg)
		case "corrupt":
			return huma.Error422UnprocessableEntity(re.Msg)
		case "too_large":
			return huma.Error413RequestEntityTooLarge(re.Msg)
		case "busy":
			return huma.Error409Conflict(re.Msg)
		case "not_found":
			return huma.Error404NotFound(re.Msg)
		}
	}
	return s.agentErr(err)
}

// rawUpload is a request whose body is a file, streamed as it arrives
// (never held whole in memory, never parsed by the framework).
type rawUpload struct {
	Filename string `header:"X-Filename" maxLength:"255" doc:"The uploaded file's name (to recognise its format)"`
	body     io.Reader
}

func (u *rawUpload) Resolve(ctx huma.Context) []error {
	u.body = ctx.BodyReader()
	return nil
}

var binaryBody = &huma.RequestBody{Required: true, Description: "The file", Content: map[string]*huma.MediaType{
	"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}},
}}

type backupNamePath struct {
	Name string `path:"name" maxLength:"200" pattern:"^easyopen5gs-[A-Za-z0-9.-]+\\.easyopen5gs-(backup|subscribers)$" doc:"The backup's file name, as listed"`
}

// restoreView is a restore's status without its token's hash.
func restoreView(st *agentapi.RestoreStatus) *agentapi.RestoreStatus {
	if st == nil {
		return nil
	}
	v := *st
	v.TokenHash = ""
	return &v
}

type backupList struct {
	Body []agentapi.BackupInfo
}

func (s *Server) registerBackup() {
	tags := []string{"backup"}

	huma.Register(s.api, huma.Operation{OperationID: "getBackupSettings", Method: http.MethodGet, Path: "/backup/settings", Summary: "Backup settings", Description: "How many full backups this host keeps and the largest file that may be uploaded for a restore. Needs backup.full.", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*struct{ Body BackupSettings }, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			set, err := s.backupSettings(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body BackupSettings }{Body: set}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "putBackupSettings", Method: http.MethodPut, Path: "/backup/settings", Summary: "Change the backup settings", Description: "Changes the local retention and the upload limit; audited (backup.settings) with the values before and after. Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *struct{ Body BackupSettings }) (*struct{ Body BackupSettings }, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			before, _ := s.backupSettings(ctx)
			b, _ := json.Marshal(in.Body)
			if _, err := s.d.DB.ExecContext(ctx, `INSERT INTO app_settings (name, value) VALUES (?, ?) ON DUPLICATE KEY UPDATE value = VALUES(value)`, backupSettingsName, string(b)); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "backup.settings", TargetType: "backup", TargetID: "settings", Details: map[string]any{"before": before, "after": in.Body}})
			return &struct{ Body BackupSettings }{Body: in.Body}, nil
		})

	list := func(ctx context.Context, kind string) (*backupList, error) {
		all, err := s.d.Agent.Backups(ctx)
		if err != nil {
			return nil, s.backupErr(err)
		}
		out := &backupList{Body: []agentapi.BackupInfo{}}
		for _, b := range all {
			if b.Kind == kind {
				out.Body = append(out.Body, b)
			}
		}
		return out, nil
	}
	huma.Register(s.api, huma.Operation{OperationID: "listFullBackups", Method: http.MethodGet, Path: "/backups/full", Summary: "Full backups stored on this host, newest first", Description: "Each stored backup with its size, SHA-256, creator, the EasyOpen5GS version that made it and its counts (subscribers, users, SUCI keys...). Safety copies made before a restore carry the label pre-restore. Needs backup.full.", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*backupList, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			return list(ctx, backupfmt.KindFull)
		})

	type fullBackupCreateInput struct {
		Body struct {
			Passphrase     string `json:"passphrase" minLength:"12" maxLength:"1024" doc:"Encrypts the backup; it can't be opened without it"`
			IncludeHistory bool   `json:"include_history,omitempty" doc:"Include the job logs (job_events, job_files) and the Overview trends (larger); off: their tables are backed up empty"`
		}
	}
	type backupJobOutput struct {
		Body struct {
			JobID uint64 `json:"job_id"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "createFullBackup", Method: http.MethodPost, Path: "/backups/full",
		Summary: "Make a full backup of EasyOpen5GS (a job)", Description: "Starts a job (kind backup.full) that the root agent runs: it dumps the easyopen5gs MariaDB database (users, roles, API tokens, the core plan and its versions, settings, the secret store with the SUCI private keys, the audit log) and the open5gs MongoDB database (subscribers, profiles), copies /etc/easyopen5gs, /var/lib/easyopen5gs, /etc/open5gs (configuration with hand edits, the TLS CA and Diameter certificates, SUCI key files), /etc/freeDiameter and every other file the configuration engine manages, Grafana's database, and the key-encryption key; then compresses and encrypts it with age (scrypt) under the passphrase. The passphrase is never stored or logged. Older backups beyond the retention are deleted. Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *fullBackupCreateInput) (*backupJobOutput, error) {
			p, err := require(ctx, auth.PermBackupFull)
			if err != nil {
				return nil, err
			}
			if err := backupfmt.CheckPassphrase(in.Body.Passphrase); err != nil {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			set, err := s.backupSettings(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			pass, history := in.Body.Passphrase, in.Body.IncludeHistory
			actor := actorOf(ctx)
			var info *agentapi.BackupInfo
			id, err := s.d.Jobs.Start(ctx, jobs.Spec{Kind: "backup.full", Title: "Full backup", CreatedBy: p.UserID, Trigger: "System, Backup & restore",
				Input: map[string]any{"include_history": history, "keep": set.KeepFull},
				Steps: []jobs.Step{{Name: "Make the backup (MariaDB, MongoDB, files, key), compress and encrypt it", Do: func(sc *jobs.StepContext) error {
					sc.Log.Secret("passphrase", pass)
					var err error
					info, err = s.d.Agent.CreateBackup(sc, agentapi.BackupCreateRequest{Passphrase: pass, IncludeHistory: history, CreatedBy: p.Username, Keep: set.KeepFull},
						func(pr agentapi.BackupProgress) {
							if pr.Message != "" {
								sc.Detail(pr.Message)
							}
						})
					if err != nil {
						s.auditWrite(ctx, audit.Entry{Actor: actor, Action: "backup.create", TargetType: "backup", TargetID: "full", Result: audit.ResultFailure, Error: err.Error(),
							Details: map[string]any{"include_history": history}})
						return err
					}
					sc.Detail(fmt.Sprintf("%s (%s)", info.Name, humanBytes(info.Size)))
					s.auditWrite(ctx, audit.Entry{Actor: actor, Action: "backup.create", TargetType: "backup", TargetID: info.Name,
						Details: map[string]any{"kind": info.Kind, "size": info.Size, "sha256": info.SHA256, "include_history": history, "counts": info.Counts}})
					return nil
				}}},
				Result: func(*jobs.StepContext) any { return info },
			})
			if err != nil {
				return nil, s.internal(err)
			}
			out := &backupJobOutput{}
			out.Body.JobID = id
			return out, nil
		})

	download := func(ctx context.Context, name string) (*huma.StreamResponse, error) {
		body, size, err := s.d.Agent.OpenBackup(ctx, name, "")
		if err != nil {
			return nil, s.backupErr(err)
		}
		s.auditWrite(ctx, audit.Entry{Action: "backup.download", TargetType: "backup", TargetID: name, Details: map[string]any{"size": size}})
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			defer body.Close()
			hc.SetHeader("Content-Type", "application/octet-stream")
			hc.SetHeader("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
			hc.SetHeader("Cache-Control", "no-store")
			if size > 0 {
				hc.SetHeader("Content-Length", strconv.FormatInt(size, 10))
			}
			_, _ = io.Copy(hc.BodyWriter(), body)
		}}, nil
	}
	huma.Register(s.api, huma.Operation{OperationID: "downloadFullBackup", Method: http.MethodGet, Path: "/backups/full/{name}/download", Summary: "Download a full backup (encrypted, as stored)", Description: "Streams the encrypted file as stored (age); compare its SHA-256 with the listing. Audited (backup.download). Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *backupNamePath) (*huma.StreamResponse, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			if backupfmt.KindOfName(in.Name) != backupfmt.KindFull {
				return nil, huma.Error404NotFound("not a full backup")
			}
			return download(ctx, in.Name)
		})

	remove := func(ctx context.Context, name string) (*struct{}, error) {
		if err := s.d.Agent.DeleteBackup(ctx, name); err != nil {
			return nil, s.backupErr(err)
		}
		s.auditWrite(ctx, audit.Entry{Action: "backup.delete", TargetType: "backup", TargetID: name})
		return nil, nil
	}
	huma.Register(s.api, huma.Operation{OperationID: "deleteFullBackup", Method: http.MethodDelete, Path: "/backups/full/{name}", Summary: "Delete a stored full backup", Description: "Deletes a stored backup and its summary. Audited (backup.delete). Needs backup.full.", Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *backupNamePath) (*struct{}, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			if backupfmt.KindOfName(in.Name) != backupfmt.KindFull {
				return nil, huma.Error404NotFound("not a full backup")
			}
			return remove(ctx, in.Name)
		})

	huma.Register(s.api, huma.Operation{OperationID: "uploadFullBackup", Method: http.MethodPost, Path: "/backups/full/upload",
		Summary: "Upload a full backup file to restore (stored encrypted, as uploaded, until it is restored or for a day)", Description: "The request body is the backup file (application/octet-stream), streamed to the agent and kept encrypted as uploaded until it is restored, discarded or a day old. Larger than the upload limit: 413. Needs backup.full.", Tags: tags, RequestBody: binaryBody},
		func(ctx context.Context, in *rawUpload) (*struct{ Body agentapi.BackupUpload }, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			up, err := s.d.Agent.UploadBackup(ctx, in.body, s.uploadLimit(ctx))
			if err != nil {
				s.auditWrite(ctx, audit.Entry{Action: "backup.upload", TargetType: "backup", TargetID: "full", Result: audit.ResultFailure, Error: err.Error(),
					Details: map[string]any{"filename": in.Filename}})
				return nil, s.backupErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "backup.upload", TargetType: "backup", TargetID: up.ID, Details: map[string]any{"filename": in.Filename, "size": up.Size, "kind": "full"}})
			return &struct{ Body agentapi.BackupUpload }{Body: *up}, nil
		})

	type fullBackupInspectInput struct {
		Body struct {
			Upload     string `json:"upload,omitempty" maxLength:"64" doc:"An uploaded file's id"`
			Name       string `json:"name,omitempty" maxLength:"200" doc:"Or a backup stored on this host"`
			Passphrase string `json:"passphrase" minLength:"1" maxLength:"4096" doc:"The backup's passphrase, or the text of an age identity file when it was made to an age public key"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "inspectFullBackup", Method: http.MethodPost, Path: "/backups/full/inspect",
		Summary: "Decrypt a full backup and verify every checksum; nothing changes. Returns what it holds, to review before restoring.", Description: "Decrypts the backup into an encrypted staging area, checks the format version and every SHA-256, and returns the manifest, how this host differs from the backup's (name, machine, addresses, core build) and a preview of what a restore changes: the counts in the backup against this host's (subscribers, users, API tokens, SUCI keys, plan versions...), the files it adds or replaces, the services it restarts. The stage expires after 30 minutes. A wrong passphrase: 422. Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *fullBackupInspectInput) (*struct{ Body agentapi.BackupInspection }, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			if (in.Body.Upload == "") == (in.Body.Name == "") {
				return nil, huma.Error422UnprocessableEntity("give an uploaded file or a stored backup")
			}
			if in.Body.Name != "" && backupfmt.KindOfName(in.Body.Name) != backupfmt.KindFull {
				return nil, huma.Error422UnprocessableEntity("this is a subscriber backup, not a full backup")
			}
			res, err := s.d.Agent.InspectBackup(ctx, agentapi.BackupInspectRequest{Upload: in.Body.Upload, Name: in.Body.Name, Passphrase: in.Body.Passphrase})
			target := in.Body.Name
			if target == "" {
				target = in.Body.Upload
			}
			if err != nil {
				s.auditWrite(ctx, audit.Entry{Action: "backup.inspect", TargetType: "backup", TargetID: target, Result: audit.ResultFailure, Error: err.Error()})
				return nil, s.backupErr(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "backup.inspect", TargetType: "backup", TargetID: target,
				Details: map[string]any{"source_host": res.Manifest.Hostname, "created": res.Manifest.Created, "backup_version": res.Manifest.EasyOpen5GSVersion}})
			return &struct{ Body agentapi.BackupInspection }{Body: *res}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "discardFullBackupInspection", Method: http.MethodDelete, Path: "/backups/full/inspect/{stage}",
		Summary: "Forget a verified backup that won't be restored (the preview was closed), with its uploaded file", Description: "Drops a staged (decrypted, re-encrypted to a key held in memory) backup and its uploaded file at once. Needs backup.full.", Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *struct {
			Stage string `path:"stage" maxLength:"64"`
		}) (*struct{}, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			if err := s.d.Agent.DiscardStage(ctx, in.Stage); err != nil {
				return nil, s.backupErr(err)
			}
			return nil, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "listFullBackupItems", Method: http.MethodGet, Path: "/backups/full/inspect/{stage}/items",
		Summary:     "Mock restore: every file and database part a restore would write, compared with this host (nothing is restored)",
		Description: "Lists what restoring the staged backup would write, item by item: every file against the live file, the database parts (subscribers per IMSI, MongoDB collections, the application database's tables in groups, Grafana's database by size and digest) and the encryption key. status is added (in the backup, not on this host), removed (on this host, not in the backup; a restore removes it), changed, unchanged or kept (a restore keeps this host's own: listen address, firewall, network records, installed-software stamps). Sorted: changed, added and removed first, then kept, then unchanged. The first call reads the live databases (a fresh read-only dump, made the way a backup is made, parsed and never loaded anywhere) and can take a while. Not available on a standby node. Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *struct {
			Stage string `path:"stage" maxLength:"64"`
		}) (*struct{ Body agentapi.MockItems }, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			res, err := s.d.Agent.MockItems(ctx, in.Stage)
			if err != nil {
				return nil, s.backupErr(err)
			}
			return &struct{ Body agentapi.MockItems }{Body: *res}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "getFullBackupItem", Method: http.MethodGet, Path: "/backups/full/inspect/{stage}/items/{id}",
		Summary:     "Mock restore: one item as text, now and in the backup, for a side-by-side diff",
		Description: "The item's id (from the list) is URL-escaped: a file's id holds slashes, send them as %2F. current is this host now, backup is what the backup holds, both rendered by the same code, at most 1 MiB each (truncated says so). language is the Monaco language id. Secret values (keys, passwords and their hashes, tokens, K and OPc, private keys, PSKs, sealed keys) never appear: each is replaced by «secret xxxxxxxx», the start of an HMAC-SHA256 under a key made for the stage and held in memory, so a changed secret differs and an unchanged one is equal (masked is true). A certificate shows its subject, names, expiry and public-key pin; a key file only its type and a keyed fingerprint. Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *struct {
			Stage string `path:"stage" maxLength:"64"`
			ID    string `path:"id" maxLength:"600" doc:"The item's id, URL-escaped"`
		}) (*struct{ Body agentapi.MockItemDetail }, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			res, err := s.d.Agent.MockItem(ctx, in.Stage, unescapeID(in.ID))
			if err != nil {
				return nil, s.backupErr(err)
			}
			return &struct{ Body agentapi.MockItemDetail }{Body: *res}, nil
		})

	type fullRestoreInput struct {
		Body struct {
			Stage           string `json:"stage" maxLength:"64" doc:"From the inspection"`
			Passphrase      string `json:"passphrase" minLength:"12" maxLength:"4096" doc:"The backup's passphrase, or the text of an age identity file; the safety copy made first is encrypted the same way"`
			ConfirmHostname string `json:"confirm_hostname" maxLength:"255" doc:"This host's name, typed to confirm"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "restoreFullBackup", Method: http.MethodPost, Path: "/backups/full/restore",
		Summary: "Restore a verified full backup onto this host (replaces its databases, configuration and key; signs everyone out)", Description: "Runs in the root agent: a safety copy of this host (encrypted the same way), stop easyopen5gs-api, the NFs and Grafana, restore MariaDB (everyone is signed out), MongoDB (the open5gs database is replaced), the files (this host's listen address, firewall, network records and installed-software stamps are kept), Grafana's database and the key (sealed again with systemd-creds), start the services, then easyopen5gs-api redeploys the restored core plan (render, validate, apply; SUCI key files written from the restored secret store). A differing network model waits on the Network page. Refused when the core software is not installed (no build stamp) or the typed host name doesn't match. Returns a token for GET /backups/restore/status. Needs backup.full.", Tags: tags},
		func(ctx context.Context, in *fullRestoreInput) (*struct{ Body agentapi.RestoreStarted }, error) {
			p, err := require(ctx, auth.PermBackupFull)
			if err != nil {
				return nil, err
			}
			res, err := s.d.Agent.StartRestore(ctx, agentapi.RestoreStartRequest{Stage: in.Body.Stage, Passphrase: in.Body.Passphrase,
				ConfirmHostname: in.Body.ConfirmHostname, Actor: p.Username, ActorIP: clientIP(ctx)})
			if err != nil {
				s.auditWrite(ctx, audit.Entry{Action: "backup.restore", TargetType: "backup", TargetID: "full", Result: audit.ResultFailure, Error: err.Error()})
				return nil, s.backupErr(err)
			}
			// This entry goes with the database the restore replaces (it is
			// in the safety copy); the restored one gets its own.
			s.auditWrite(ctx, audit.Entry{Action: "backup.restore", TargetType: "backup", TargetID: res.ID, Details: map[string]any{"state": "started"}})
			return &struct{ Body agentapi.RestoreStarted }{Body: *res}, nil
		})

	type restoreStatusInput struct {
		Token string `header:"X-Restore-Token" maxLength:"128" doc:"The token the restore returned"`
	}
	huma.Register(s.api, huma.Operation{OperationID: "getRestoreStatus", Method: http.MethodGet, Path: "/backups/restore/status",
		Summary: "A full restore's progress, for the page that started it (no sign-in: the restore signs everyone out; the token it returned is the key)", Description: "No sign-in (the restore signs everyone out): the X-Restore-Token header that POST /backups/full/restore returned is the key. Phases, warnings, the safety copy's name and the redeploy job.", Tags: tags},
		func(ctx context.Context, in *restoreStatusInput) (*struct{ Body agentapi.RestoreStatus }, error) {
			st, err := s.d.Agent.RestoreStatus(ctx)
			if err != nil {
				return nil, s.backupErr(err)
			}
			if !backup.CheckToken(st, in.Token) {
				return nil, huma.Error404NotFound("no restore with this token")
			}
			return &struct{ Body agentapi.RestoreStatus }{Body: *restoreView(st)}, nil
		})

	type lastRestoreOutput struct {
		Body struct {
			Restore *agentapi.RestoreStatus `json:"restore,omitempty" required:"false" doc:"Absent when this host was never restored"`
		}
	}
	huma.Register(s.api, huma.Operation{OperationID: "getLastRestore", Method: http.MethodGet, Path: "/backups/full/restore/last",
		Summary: "The last full restore on this host", Description: "The last restore's phases and outcome on this host, or nothing. Needs backup.full.", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*lastRestoreOutput, error) {
			if _, err := require(ctx, auth.PermBackupFull); err != nil {
				return nil, err
			}
			st, err := s.d.Agent.RestoreStatus(ctx)
			if err != nil {
				return nil, s.backupErr(err)
			}
			out := &lastRestoreOutput{}
			out.Body.Restore = restoreView(st)
			return out, nil
		})
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// Restorer is what finishing a restore needs.
type Restorer interface {
	RedeployRestored(ctx context.Context, actorName, actorIP string) (uint64, error)
}

// FinishRestore completes a full restore when easyopen5gs-api starts on the
// restored database: it records the restore in the restored audit log and
// redeploys the restored core plan through the normal render,
// validate and apply path, reporting the outcome to the agent (the
// restore page follows it there). The returned channel closes once that
// deployment has finished (at once when no restore is waiting), so the
// configuration watcher doesn't record the host's old files as changes
// first.
func FinishRestore(ctx context.Context, agent *agentapi.Client, core Restorer, runner *jobs.Runner, al *audit.Logger, log interface {
	Info(string, ...any)
	Warn(string, ...any)
	Error(string, ...any)
}) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		var st *agentapi.RestoreStatus
		var err error
		for i := 0; i < 10; i++ {
			if st, err = agent.RestoreStatus(ctx); err == nil {
				break
			}
			time.Sleep(time.Second)
		}
		if err != nil || st == nil || st.State != agentapi.RestoreAwaitingDeploy {
			return
		}
		actor := audit.Actor{Type: "user", Name: st.Actor, IP: st.ActorIP}
		report := func(r agentapi.RestoreReport) {
			r.ID = st.ID
			if _, err := agent.ReportRestore(context.WithoutCancel(ctx), r); err != nil {
				log.Warn("restore: reporting to the agent failed", "err", err)
			}
		}
		details := map[string]any{"restore_id": st.ID, "backup": st.Source.Name, "backup_host": st.Source.Hostname, "backup_created": st.Source.Created,
			"backup_version": st.Source.EasyOpen5GSVersion, "safety_copy": st.SafetyCopy, "network_pending": st.NetworkPending, "warnings": len(st.Warnings)}
		_ = al.Write(ctx, audit.Entry{Actor: actor, Action: "backup.restore", TargetType: "backup", TargetID: st.Source.Name, Details: details})
		log.Info("restore: redeploying the restored core plan", "restore", st.ID)
		report(agentapi.RestoreReport{State: agentapi.RestoreDeploying, Detail: "Starting the deployment"})
		jobID, err := core.RedeployRestored(ctx, st.Actor+" (restore)", st.ActorIP)
		if err != nil {
			log.Error("restore: the deployment didn't start", "err", err)
			report(agentapi.RestoreReport{State: agentapi.RestoreDeployFailed, Error: "The deployment didn't start: " + err.Error()})
			return
		}
		if jobID == 0 {
			report(agentapi.RestoreReport{State: agentapi.RestoreDone, Detail: "No core plan was deployed when the backup was made: nothing to redeploy"})
			return
		}
		report(agentapi.RestoreReport{State: agentapi.RestoreDeploying, DeployJobID: jobID, Detail: fmt.Sprintf("Job %d", jobID)})
		waiting := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			j, err := runner.Get(ctx, jobID)
			if err != nil {
				continue
			}
			if j.FinishedAt == nil {
				// A plan that adds addresses on this host (a new host, say)
				// changes the network, and a risky change waits for Keep:
				// say so where the restore is followed.
				if d := networkWait(j); d != "" && d != waiting {
					waiting = d
					report(agentapi.RestoreReport{State: agentapi.RestoreDeploying, DeployJobID: jobID,
						Detail: fmt.Sprintf("Job %d: %s. Sign in and keep it on the Network page before then, or it is rolled back and the redeploy fails", jobID, d)})
				}
				continue
			}
			if j.Status == jobs.StatusSucceeded {
				report(agentapi.RestoreReport{State: agentapi.RestoreDone, DeployJobID: jobID, Detail: fmt.Sprintf("Deployed (job %d)", jobID)})
			} else {
				report(agentapi.RestoreReport{State: agentapi.RestoreDeployFailed, DeployJobID: jobID, Error: fmt.Sprintf("The deployment (job %d) failed: %s", jobID, j.Error)})
			}
			return
		}
	}()
	return done
}

// networkWait is the detail of the deployment step that waits for a
// network change to be kept, or "".
func networkWait(j *jobs.Job) string {
	for _, s := range j.Steps {
		if s.Status == jobs.StatusRunning && strings.Contains(s.Detail, "waits for Keep") {
			return s.Detail
		}
	}
	return ""
}

// unescapeID undoes the URL escaping of an item id left in a path value
// (the router may hand it over still escaped: an id holds slashes).
func unescapeID(id string) string {
	if strings.Contains(id, "%") {
		if u, err := url.PathUnescape(id); err == nil {
			return u
		}
	}
	return id
}
