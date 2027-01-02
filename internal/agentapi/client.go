package agentapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/osupdate"
)

// Client talks to easyopen5gs-agent over its Unix socket.
type Client struct {
	http *http.Client
}

// RemoteError is an error reported by the agent.
type RemoteError struct {
	Status int
	Code   string
	Msg    string
}

func (e *RemoteError) Error() string { return e.Msg }

// IsCode reports whether err is an agent error with the given code.
func IsCode(err error, code string) bool {
	var re *RemoteError
	return errors.As(err, &re) && re.Code == code
}

// NewClient returns a client for the socket path.
func NewClient(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    8,
		IdleConnTimeout: 60 * time.Second,
	}
	return &Client{http: &http.Client{Transport: tr}}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("agent unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e Error
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return &RemoteError{Status: resp.StatusCode, Code: e.Code, Msg: e.Error}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Host returns host information.
func (c *Client) Host(ctx context.Context) (*HostInfo, error) {
	var out HostInfo
	return &out, c.do(ctx, http.MethodGet, "/v1/host", nil, &out)
}

// ReadFile reads a file.
func (c *Client) ReadFile(ctx context.Context, path string) (*FileInfo, error) {
	var out FileInfo
	return &out, c.do(ctx, http.MethodPost, "/v1/files/read", FileReadRequest{Path: path}, &out)
}

// StatFiles returns hashes and metadata.
func (c *Client) StatFiles(ctx context.Context, paths []string) ([]FileInfo, error) {
	var out FileStatResponse
	return out.Files, c.do(ctx, http.MethodPost, "/v1/files/stat", FileStatRequest{Paths: paths}, &out)
}

// ListFiles lists files under dir.
func (c *Client) ListFiles(ctx context.Context, dir string) ([]FileInfo, error) {
	var out FileListResponse
	return out.Files, c.do(ctx, http.MethodPost, "/v1/files/list", FileListRequest{Dir: dir}, &out)
}

// WriteFiles writes a batch atomically.
func (c *Client) WriteFiles(ctx context.Context, req FileWriteBatchRequest) ([]FileInfo, error) {
	var out FileWriteBatchResponse
	return out.Files, c.do(ctx, http.MethodPost, "/v1/files/write", req, &out)
}

// Validate runs a native validator.
func (c *Client) Validate(ctx context.Context, req ValidateRequest) (*ValidateResponse, error) {
	var out ValidateResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/validate", req, &out)
}

// Units returns unit states; empty names list all allow-listed units.
func (c *Client) Units(ctx context.Context, names []string) ([]UnitStatus, error) {
	var out UnitsResponse
	return out.Units, c.do(ctx, http.MethodPost, "/v1/units/status", UnitsRequest{Units: names}, &out)
}

// UnitAction starts/stops/restarts/reloads/enables/disables a unit.
func (c *Client) UnitAction(ctx context.Context, unit, action string) (*UnitActionResponse, error) {
	var out UnitActionResponse
	return &out, c.do(ctx, http.MethodPost, "/v1/units/action", UnitActionRequest{Unit: unit, Action: action}, &out)
}

// Journal returns recent log lines for a unit. If follow is true, entries
// are delivered to fn until ctx is cancelled.
func (c *Client) Journal(ctx context.Context, unit string, lines int, follow bool, fn func(JournalEntry)) error {
	q := url.Values{}
	q.Set("unit", unit)
	q.Set("lines", strconv.Itoa(lines))
	if follow {
		q.Set("follow", "1")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent/v1/journal?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("agent unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e Error
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
		return &RemoteError{Status: resp.StatusCode, Code: e.Code, Msg: e.Error}
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var e JournalEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			fn(e)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}

// Prerequisites reports whether the core software is installed.
func (c *Client) Prerequisites(ctx context.Context) ([]Prerequisite, error) {
	var out struct {
		Items []Prerequisite `json:"items"`
	}
	err := c.do(ctx, "GET", "/v1/host/prerequisites", nil, &out)
	return out.Items, err
}

// Crashes lists the crashes of EasyOpen5GS's services in the last days.
func (c *Client) Crashes(ctx context.Context, days int) ([]Crash, error) {
	var out struct {
		Items []Crash `json:"items"`
	}
	err := c.do(ctx, "GET", "/v1/crashes?days="+strconv.Itoa(days), nil, &out)
	return out.Items, err
}

// Listeners lists the sockets each named unit's processes listen on.
func (c *Client) Listeners(ctx context.Context, units []string) ([]UnitListeners, error) {
	var out ListenersResponse
	err := c.do(ctx, http.MethodPost, "/v1/listeners", UnitsRequest{Units: units}, &out)
	return out.Units, err
}

// NetState returns the live network state.
func (c *Client) NetState(ctx context.Context) (*NetState, error) {
	var out NetState
	return &out, c.do(ctx, "GET", "/v1/net/state", nil, &out)
}

// NetApply applies a network change; it rolls back unless committed in time.
func (c *Client) NetApply(ctx context.Context, req NetApplyRequest) (*NetTx, error) {
	var out NetTx
	return &out, c.do(ctx, "POST", "/v1/net/apply", req, &out)
}

// NetCommit keeps a pending network change.
func (c *Client) NetCommit(ctx context.Context, id string) (*NetTx, error) {
	var out NetTx
	return &out, c.do(ctx, "POST", "/v1/net/commit", map[string]string{"id": id}, &out)
}

// NetRollback reverts a pending network change now.
func (c *Client) NetRollback(ctx context.Context, id string) (*NetTx, error) {
	var out NetTx
	return &out, c.do(ctx, "POST", "/v1/net/rollback", map[string]string{"id": id}, &out)
}

// NetTransactions lists recent network transactions, newest first.
func (c *Client) NetTransactions(ctx context.Context) ([]NetTx, error) {
	var out []NetTx
	return out, c.do(ctx, "GET", "/v1/net/tx", nil, &out)
}

// OSUpdates returns the pending-restart report: services on outdated
// libraries (needrestart), the reboot flag and the update policy's state.
func (c *Client) OSUpdates(ctx context.Context) (*osupdate.Report, error) {
	var out osupdate.Report
	return &out, c.do(ctx, "GET", "/v1/host/os-updates", nil, &out)
}

// TimeState returns the host's clock state.
func (c *Client) TimeState(ctx context.Context) (*TimeState, error) {
	var out TimeState
	return &out, c.do(ctx, "GET", "/v1/host/time", nil, &out)
}

// TimeApply replaces EasyOpen5GS's chrony files and restarts chrony.
func (c *Client) TimeApply(ctx context.Context, req TimeApplyRequest) (*TimeState, error) {
	var out TimeState
	return &out, c.do(ctx, "POST", "/v1/host/time", req, &out)
}

// TimeSync makes chrony measure its sources at once and step the clock to
// them.
func (c *Client) TimeSync(ctx context.Context) (*TimeState, error) {
	var out TimeState
	return &out, c.do(ctx, "POST", "/v1/host/time/sync", struct{}{}, &out)
}

// TimeSet sets the host's clock by hand; refused while it follows NTP.
func (c *Client) TimeSet(ctx context.Context, req TimeSetRequest) (*TimeState, error) {
	var out TimeState
	return &out, c.do(ctx, "POST", "/v1/host/time/set", req, &out)
}

// Timezones lists the timezones the host knows.
func (c *Client) Timezones(ctx context.Context) ([]string, error) {
	var out []string
	return out, c.do(ctx, "GET", "/v1/host/timezones", nil, &out)
}

// HostSettings changes the timezone and/or hostname.
func (c *Client) HostSettings(ctx context.Context, req HostSettingsRequest) (*TimeState, error) {
	var out TimeState
	return &out, c.do(ctx, "POST", "/v1/host/settings", req, &out)
}

// DiameterCert makes sure an NF's freeDiameter certificate is issued to its
// Diameter Identity (kept or issued).
func (c *Client) DiameterCert(ctx context.Context, nf, identity string) (*DiameterCertResponse, error) {
	var out DiameterCertResponse
	err := c.do(ctx, http.MethodPost, "/v1/core/diameter-cert", DiameterCertRequest{NF: nf, Identity: identity}, &out)
	return &out, err
}

// Reboot schedules a host reboot five seconds from now (a transient systemd
// unit) and returns at once, so the caller can answer and audit first.
func (c *Client) Reboot(ctx context.Context, req RebootRequest) (*RebootResult, error) {
	var out RebootResult
	return &out, c.do(ctx, "POST", "/v1/host/reboot", req, &out)
}

// ChronyStatus is chronyd's live state (tracking, sources, sourcestats,
// clients, serverstats).
func (c *Client) ChronyStatus(ctx context.Context) (*ChronyStatus, error) {
	var out ChronyStatus
	return &out, c.do(ctx, "GET", "/v1/host/chrony/status", nil, &out)
}

// NTSCerts lists the NTS server certificates installed for chronyd.
func (c *Client) NTSCerts(ctx context.Context) ([]NTSCert, error) {
	var out []NTSCert
	return out, c.do(ctx, "GET", "/v1/host/chrony/nts", nil, &out)
}

// NTSCertInstall installs (or replaces) an NTS server certificate and key.
func (c *Client) NTSCertInstall(ctx context.Context, req NTSCertRequest) (*NTSCert, error) {
	var out NTSCert
	return &out, c.do(ctx, "POST", "/v1/host/chrony/nts", req, &out)
}

// NTSCertRemove removes an NTS server certificate no chrony line uses.
func (c *Client) NTSCertRemove(ctx context.Context, name string) error {
	return c.do(ctx, "DELETE", "/v1/host/chrony/nts?name="+url.QueryEscape(name), nil, nil)
}

// DispatchHostjob asks the agent to start a queued host job now (it also
// sweeps by itself every few seconds).
func (c *Client) DispatchHostjob(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/hostjobs/dispatch", map[string]string{"id": id}, nil)
}
