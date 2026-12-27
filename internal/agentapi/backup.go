package agentapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/backupfmt"
)

// BackupInfo describes a stored backup without opening it (its manifest
// is encrypted; this is the plaintext summary kept beside it).
type BackupInfo struct {
	Name               string         `json:"name"`
	Kind               string         `json:"kind" enum:"full,subscribers"`
	Size               int64          `json:"size"`
	Created            time.Time      `json:"created"`
	CreatedBy          string         `json:"created_by"`
	Hostname           string         `json:"hostname"`
	EasyOpen5GSVersion string         `json:"easyopen5gs_version"`
	Label              string         `json:"label,omitempty" doc:"pre-restore: the safety copy made before a restore"`
	Counts             map[string]int `json:"counts"`
	IncludeHistory     bool           `json:"include_history"`
	SHA256             string         `json:"sha256" doc:"SHA-256 of the encrypted file, to check a downloaded copy"`
}

// BackupCreateRequest makes a full backup.
type BackupCreateRequest struct {
	// Passphrase or Recipient (age public keys, one per line) say how the
	// backup is encrypted; exactly one is given.
	Passphrase     string `json:"passphrase,omitempty"`
	Recipient      string `json:"recipient,omitempty"`
	IncludeHistory bool   `json:"include_history"`
	CreatedBy      string `json:"created_by"`
	// Keep is how many full backups to keep (older ones are deleted
	// after this one is made); 0 keeps all.
	Keep int `json:"keep"`
}

// BackupProgress is one line of a backup's progress stream; the last
// line has Info or Error.
type BackupProgress struct {
	Stage   string      `json:"stage"`
	Message string      `json:"message"`
	Done    int         `json:"done"`
	Total   int         `json:"total"`
	Info    *BackupInfo `json:"info,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// BackupUpload is an uploaded backup waiting to be inspected.
type BackupUpload struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
}

// BackupInspectRequest decrypts and verifies a backup: an upload or a
// stored backup.
type BackupInspectRequest struct {
	Upload string `json:"upload,omitempty"`
	Name   string `json:"name,omitempty"`
	// Passphrase is the backup's passphrase, or the text of an age
	// identity file when it was encrypted to a public key.
	Passphrase string `json:"passphrase"`
}

// BackupHostCheck compares the backup's host with this one.
type BackupHostCheck struct {
	Hostname      string `json:"hostname" doc:"This host's name"`
	SameHostname  bool   `json:"same_hostname"`
	SameMachine   bool   `json:"same_machine" doc:"The backup was made on this machine (same machine-id)"`
	SameAddresses bool   `json:"same_addresses" doc:"The backup's host had the same interface addresses"`
	// Missing are addresses the backup's host had that this one hasn't.
	Missing []string `json:"missing_addresses"`
}

// BackupCount compares one count of the backup with this host's.
type BackupCount struct {
	Key    string `json:"key" doc:"subscribers, profiles, users, api_tokens, secrets, suci_keys, plan_versions, audit_entries"`
	Label  string `json:"label"`
	Backup int    `json:"backup" doc:"In the backup (-1 when the backup didn't record it)"`
	Host   int    `json:"host" doc:"On this host now (-1 when it couldn't be read)"`
}

// BackupChanges is what a restore would change on this host.
type BackupChanges struct {
	Counts []BackupCount `json:"counts" doc:"What the restored databases hold against what this host holds now"`
	// Files is what writing the backed-up files does.
	FilesAdded     int `json:"files_added" doc:"Files the host lacks; the restore creates them"`
	FilesChanged   int `json:"files_changed" doc:"Files that differ from the backup's; the restore replaces them"`
	FilesUnchanged int `json:"files_unchanged" doc:"Files already identical; left alone"`
	FilesKept      int `json:"files_kept" doc:"Files kept as this host has them (listen address, firewall, network change records)"`
	FilesRemoved   int `json:"files_removed" doc:"Files the backup lacks in a directory the restore makes exactly the backup's (the SUCI key files in /etc/open5gs/hnet); the restore removes them"`
	// Paths lists the added, changed and removed files (at most 500).
	Paths []string `json:"paths"`
	// Restart are running services restarted for their changed configuration.
	Restart []string `json:"restart"`
	// Build compares the core build (install.sh's build stamp).
	BackupBuild string `json:"backup_build" doc:"The core build installed where the backup was made"`
	HostBuild   string `json:"host_build" doc:"The core build installed here (empty: none; the restore is refused until install.sh has run)"`
}

// BackupInspection is a verified backup, staged for a restore.
type BackupInspection struct {
	Stage    string             `json:"stage" doc:"Pass to the restore"`
	Expires  time.Time          `json:"expires"`
	Manifest backupfmt.Manifest `json:"manifest"`
	Host     BackupHostCheck    `json:"host"`
	Changes  BackupChanges      `json:"changes" doc:"What restoring this backup changes on this host"`
	Version  string             `json:"version" doc:"This EasyOpen5GS's version"`
	Warnings []string           `json:"warnings"`
}

// Mock restore item statuses (MockItem.Status).
const (
	ItemAdded     = "added"
	ItemRemoved   = "removed"
	ItemChanged   = "changed"
	ItemUnchanged = "unchanged"
	ItemKept      = "kept"
)

// MockItem is one thing a restore would write, compared with this host:
// a file, a database part or a secret.
type MockItem struct {
	ID       string `json:"id" doc:"Opaque and stable for the stage; URL-escape it in a path"`
	Group    string `json:"group" enum:"files,database,secrets"`
	Kind     string `json:"kind" doc:"file, directory, subscribers, collection, users, tokens, settings, plan, links, tables, sqlite, key..."`
	Name     string `json:"name"`
	Status   string `json:"status" enum:"added,removed,changed,unchanged,kept" doc:"added: in the backup, not on this host. removed: on this host, not in the backup (a restore removes it). kept: a restore keeps this host's own."`
	Diffable bool   `json:"diffable" doc:"False for a binary item: only its summary (size and sha256) is shown"`
	Summary  string `json:"summary"`
}

// MockItems lists the items of a staged backup.
type MockItems struct {
	Stage string     `json:"stage"`
	Items []MockItem `json:"items" doc:"Changed, added and removed first, then kept, then unchanged"`
}

// MockItemRequest names one item of a stage.
type MockItemRequest struct {
	Stage string `json:"stage"`
	ID    string `json:"id,omitempty"`
}

// MockItemDetail is one item rendered from this host now and from the
// backup, as text for a side-by-side diff. Secrets are never in it.
type MockItemDetail struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Language  string `json:"language" enum:"yaml,json,ini,shell,xml,sql,text"`
	Current   string `json:"current" doc:"This host now"`
	Backup    string `json:"backup" doc:"What the backup holds"`
	Masked    bool   `json:"masked" doc:"A secret value was replaced by «secret xxxxxxxx» (a keyed hash held only for this stage)"`
	Truncated bool   `json:"truncated" doc:"At most 1 MiB of text is returned per side"`
	Note      string `json:"note"`
}

// RestoreStartRequest starts a full restore of a staged backup.
type RestoreStartRequest struct {
	Stage           string `json:"stage"`
	Passphrase      string `json:"passphrase"`
	ConfirmHostname string `json:"confirm_hostname"`
	Actor           string `json:"actor"`
	ActorIP         string `json:"actor_ip,omitempty"`
}

// RestoreStarted is a started restore and the token that reads its
// status after the restore signed everyone out.
type RestoreStarted struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

// Restore states.
const (
	RestoreRunning        = "running"
	RestoreAwaitingDeploy = "awaiting_deploy"
	RestoreDeploying      = "deploying"
	RestoreDone           = "done"
	RestoreFailed         = "failed"
	RestoreDeployFailed   = "deploy_failed"
)

// RestorePhase is one phase of a restore.
type RestorePhase struct {
	Name     string     `json:"name"`
	Title    string     `json:"title"`
	State    string     `json:"state" enum:"pending,running,done,failed,skipped"`
	Detail   string     `json:"detail,omitempty"`
	Started  *time.Time `json:"started,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
}

// RestoreSource is what was restored.
type RestoreSource struct {
	Name               string    `json:"name"`
	Hostname           string    `json:"hostname"`
	Created            time.Time `json:"created"`
	CreatedBy          string    `json:"created_by"`
	EasyOpen5GSVersion string    `json:"easyopen5gs_version"`
}

// RestoreStatus is a full restore's progress, kept in a file so it
// survives easyopen5gs-api restarting and its database being replaced.
type RestoreStatus struct {
	ID       string         `json:"id"`
	State    string         `json:"state" enum:"running,awaiting_deploy,deploying,done,failed,deploy_failed"`
	Phases   []RestorePhase `json:"phases"`
	Source   RestoreSource  `json:"source"`
	Actor    string         `json:"actor"`
	ActorIP  string         `json:"actor_ip,omitempty"`
	Started  time.Time      `json:"started"`
	Finished *time.Time     `json:"finished,omitempty"`
	Error    string         `json:"error,omitempty"`
	Warnings []string       `json:"warnings"`
	// SafetyCopy is the backup of the host made before anything changed.
	SafetyCopy  string `json:"safety_copy,omitempty"`
	DeployJobID uint64 `json:"deploy_job_id,omitempty"`
	// NetworkPending: the backup's network settings differ from this
	// host's and wait on the Network page.
	NetworkPending bool `json:"network_pending"`
	// TokenHash is the SHA-256 of the status token (hex).
	TokenHash string `json:"token_hash,omitempty" hidden:"true"`
}

// RestoreReport is easyopen5gs-api's account of the deployment after a restore.
type RestoreReport struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	DeployJobID uint64 `json:"deploy_job_id,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Error       string `json:"error,omitempty"`
}

// BackupPruneRequest deletes the oldest backups of a kind beyond Keep.
type BackupPruneRequest struct {
	Kind string `json:"kind"`
	Keep int    `json:"keep"`
}

// Backups lists the stored backups, newest first.
func (c *Client) Backups(ctx context.Context) ([]BackupInfo, error) {
	var out []BackupInfo
	return out, c.do(ctx, http.MethodGet, "/v1/backup/list", nil, &out)
}

// CreateBackup makes a full backup, reporting progress as it goes.
func (c *Client) CreateBackup(ctx context.Context, req BackupCreateRequest, progress func(BackupProgress)) (*BackupInfo, error) {
	resp, err := c.post(ctx, "/v1/backup/create", req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var p BackupProgress
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			continue
		}
		if p.Error != "" {
			return nil, &RemoteError{Status: http.StatusInternalServerError, Code: "failed", Msg: p.Error}
		}
		if p.Info != nil {
			return p.Info, nil
		}
		if progress != nil {
			progress(p)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("agent: backup progress: %w", err)
	}
	return nil, fmt.Errorf("agent: the backup ended without a result")
}

// StoreBackup stores an encrypted backup the API made (a subscriber
// backup) under name, with its plaintext summary.
func (c *Client) StoreBackup(ctx context.Context, info BackupInfo, body io.Reader) (*BackupInfo, error) {
	meta, err := json.Marshal(info)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://agent/v1/backup/store", body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Backup-Info", base64.RawURLEncoding.EncodeToString(meta))
	var out BackupInfo
	return &out, c.send(req, &out)
}

// UploadBackup stores an uploaded backup file (at most limit bytes) for
// inspection.
func (c *Client) UploadBackup(ctx context.Context, body io.Reader, limit int64) (*BackupUpload, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://agent/v1/backup/upload?limit="+strconv.FormatInt(limit, 10), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var out BackupUpload
	return &out, c.send(req, &out)
}

// OpenBackup streams a stored backup (name) or an upload (id) as stored:
// encrypted.
func (c *Client) OpenBackup(ctx context.Context, name, upload string) (io.ReadCloser, int64, error) {
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	if upload != "" {
		q.Set("upload", upload)
	}
	resp, err := c.get(ctx, "/v1/backup/download?"+q.Encode())
	if err != nil {
		return nil, 0, err
	}
	return resp.Body, resp.ContentLength, nil
}

// DeleteBackup deletes a stored backup.
func (c *Client) DeleteBackup(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/v1/backup/delete", map[string]string{"name": name}, nil)
}

// DeleteUpload deletes an upload.
func (c *Client) DeleteUpload(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/backup/delete", map[string]string{"upload": id}, nil)
}

// DiscardStage forgets a verified full backup that won't be restored.
func (c *Client) DiscardStage(ctx context.Context, stage string) error {
	return c.do(ctx, http.MethodPost, "/v1/backup/discard", map[string]string{"stage": stage}, nil)
}

// PruneBackups deletes the oldest backups of a kind beyond keep.
func (c *Client) PruneBackups(ctx context.Context, kind string, keep int) ([]string, error) {
	var out []string
	return out, c.do(ctx, http.MethodPost, "/v1/backup/prune", BackupPruneRequest{Kind: kind, Keep: keep}, &out)
}

// InspectBackup decrypts and verifies a full backup into a staging area.
func (c *Client) InspectBackup(ctx context.Context, req BackupInspectRequest) (*BackupInspection, error) {
	var out BackupInspection
	return &out, c.do(ctx, http.MethodPost, "/v1/backup/inspect", req, &out)
}

// MockItems lists what restoring a staged backup would write, against this host.
func (c *Client) MockItems(ctx context.Context, stage string) (*MockItems, error) {
	var out MockItems
	return &out, c.do(ctx, http.MethodPost, "/v1/backup/items", MockItemRequest{Stage: stage}, &out)
}

// MockItem renders one item of a staged backup, now and in the backup.
func (c *Client) MockItem(ctx context.Context, stage, id string) (*MockItemDetail, error) {
	var out MockItemDetail
	return &out, c.do(ctx, http.MethodPost, "/v1/backup/item", MockItemRequest{Stage: stage, ID: id}, &out)
}

// StartRestore starts restoring a staged full backup.
func (c *Client) StartRestore(ctx context.Context, req RestoreStartRequest) (*RestoreStarted, error) {
	var out RestoreStarted
	return &out, c.do(ctx, http.MethodPost, "/v1/backup/restore", req, &out)
}

// RestoreStatus returns the last restore's status (nil if there was none).
func (c *Client) RestoreStatus(ctx context.Context) (*RestoreStatus, error) {
	var out *RestoreStatus
	return out, c.do(ctx, http.MethodGet, "/v1/backup/restore/status", nil, &out)
}

// ReportRestore records the deployment after a restore.
func (c *Client) ReportRestore(ctx context.Context, r RestoreReport) (*RestoreStatus, error) {
	var out RestoreStatus
	return &out, c.do(ctx, http.MethodPost, "/v1/backup/restore/report", r, &out)
}

// post performs a POST whose body the caller reads; agent errors are decoded.
func (c *Client) post(ctx context.Context, path string, in any) (*http.Response, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://agent"+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("agent unavailable: %w", err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, remoteErr(resp)
	}
	return resp, nil
}

// send performs req and decodes the JSON answer into out.
func (c *Client) send(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("agent unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return remoteErr(resp)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func remoteErr(resp *http.Response) error {
	var e Error
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
	if e.Error == "" {
		e.Error = resp.Status
	}
	return &RemoteError{Status: resp.StatusCode, Code: e.Code, Msg: e.Error}
}

// get performs a GET whose body the caller reads; agent errors are decoded.
func (c *Client) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("agent unavailable: %w", err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, remoteErr(resp)
	}
	return resp, nil
}
