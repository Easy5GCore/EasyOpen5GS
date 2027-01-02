package link

// The phone behind each IMSI as EasyIMS names it. EasyIMS reads the SIP
// User-Agent of each phone's REGISTER and posts the result (POST
// /link/devices); the core keeps it per IMSI and per TAC so the Subscribers
// page can show "iPhone · iOS 27.3" instead of a bare TAC. Optional on both
// sides: an EasyIMS that sends nothing leaves the core as it was.

import (
	"context"
	"database/sql"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/subscribers"
)

// MaxDevicesPerCall bounds one devices call.
const MaxDevicesPerCall = 5000

var (
	imsiRe = regexp.MustCompile(`^[0-9]{6,15}$`)
	tacRe  = regexp.MustCompile(`^[0-9]{8}$`)
)

// DeviceReport is one subscriber's device as EasyIMS reports it.
type DeviceReport struct {
	IMSI       string    `json:"imsi" example:"001010000000001" doc:"The subscriber's IMSI"`
	Name       string    `json:"name" example:"iPhone · iOS 27.3" doc:"The device as EasyIMS shows it: vendor, model and OS in one line (the clipped User-Agent when nothing was recognised)"`
	ModelName  string    `json:"model_name,omitempty" required:"false" example:"iPhone" doc:"The same without the OS; the name every phone with this TAC gets. Empty: the User-Agent named no model"`
	Vendor     string    `json:"vendor,omitempty" required:"false" example:"Apple" doc:"The maker, when recognised"`
	Model      string    `json:"model,omitempty" required:"false" example:"iPhone" doc:"The model, when recognised"`
	OS         string    `json:"os,omitempty" required:"false" example:"iOS 27.3" doc:"The operating system and version, when the User-Agent gave them"`
	TAC        string    `json:"tac,omitempty" required:"false" example:"35027005" doc:"The first 8 digits of the IMEI, when the REGISTER's +sip.instance carried one"`
	Recognised bool      `json:"recognised" doc:"True when a vendor or model was read from the User-Agent"`
	Registered bool      `json:"registered" doc:"True while the phone is registered to the IMS now"`
	LastSeen   time.Time `json:"last_seen" doc:"When EasyIMS last saw the phone register"`
}

// DevicesRequest is POST /link/devices.
type DevicesRequest struct {
	SentAt  time.Time      `json:"sent_at" required:"false" doc:"EasyIMS's clock when it sent this"`
	Devices []DeviceReport `json:"devices" maxItems:"5000" doc:"The device of every subscriber EasyIMS has seen; a subscriber it lacks is left as it was"`
}

// DevicesResult answers it.
type DevicesResult struct {
	Stored int `json:"stored" doc:"Devices stored"`
	TACs   int `json:"tacs" doc:"TAC names learned or refreshed"`
}

// Device is a stored device.
type Device struct {
	IMSI       string    `json:"imsi"`
	Name       string    `json:"name"`
	Vendor     string    `json:"vendor,omitempty" required:"false"`
	Model      string    `json:"model,omitempty" required:"false"`
	OS         string    `json:"os,omitempty" required:"false"`
	TAC        string    `json:"tac,omitempty" required:"false" doc:"From EasyIMS's +sip.instance; empty when the phone sent none"`
	Registered bool      `json:"registered" doc:"Registered to the IMS when EasyIMS last reported"`
	LastSeen   time.Time `json:"last_seen" doc:"When EasyIMS last saw the phone register"`
	ReceivedAt time.Time `json:"received_at" doc:"When the core last received this report"`
	Source     string    `json:"source" doc:"The EasyIMS that reported it (its link name)"`
}

// TACName is the model a TAC was seen as.
type TACName struct {
	TAC        string    `json:"tac"`
	Name       string    `json:"name"`
	Vendor     string    `json:"vendor,omitempty" required:"false"`
	Model      string    `json:"model,omitempty" required:"false"`
	LastSeen   time.Time `json:"last_seen"`
	ReceivedAt time.Time `json:"received_at"`
	Source     string    `json:"source"`
}

// DeviceStore keeps the devices.
type DeviceStore interface {
	PutDevices(ctx context.Context, source string, in []DeviceReport, now time.Time) (DevicesResult, error)
	Devices(ctx context.Context) ([]Device, []TACName, error)
}

func clipStr(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// CleanDevices drops what cannot be stored (a bad IMSI, an empty name) and
// clips the text; the rest is returned. TAC must be 8 digits or is dropped.
func CleanDevices(in []DeviceReport) []DeviceReport {
	out := make([]DeviceReport, 0, len(in))
	for _, d := range in {
		d.IMSI, d.Name = strings.TrimSpace(d.IMSI), clipStr(d.Name, 255)
		if !imsiRe.MatchString(d.IMSI) || d.Name == "" {
			continue
		}
		d.ModelName, d.Vendor, d.Model, d.OS = clipStr(d.ModelName, 255), clipStr(d.Vendor, 64), clipStr(d.Model, 128), clipStr(d.OS, 64)
		if d.TAC = strings.TrimSpace(d.TAC); !tacRe.MatchString(d.TAC) {
			d.TAC = ""
		}
		out = append(out, d)
	}
	return out
}

// tacName is the name a TAC takes from a report, "" when it names none.
func tacName(d DeviceReport) string {
	if d.TAC == "" || !d.Recognised {
		return ""
	}
	if d.ModelName != "" {
		return d.ModelName
	}
	return strings.TrimSpace(d.Vendor + " " + d.Model)
}

// ---------------------------------------------------------------- SQL

// SQLDeviceStore is the MariaDB store (migration 00016_ims_devices).
type SQLDeviceStore struct{ DB *sql.DB }

// PutDevices upserts the devices and the TAC names they carry. A report
// older than the stored one does not replace it.
func (s SQLDeviceStore) PutDevices(ctx context.Context, source string, in []DeviceReport, now time.Time) (DevicesResult, error) {
	in = CleanDevices(in)
	var res DevicesResult
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	source = clipStr(source, 64)
	for _, d := range in {
		ls := d.LastSeen.UTC()
		if d.LastSeen.IsZero() {
			ls = now.UTC()
		}
		// The TAC survives a report without one (the same phone, a REGISTER
		// that sent no +sip.instance); the stored row wins when it is newer.
		if _, err := tx.ExecContext(ctx, `INSERT INTO ims_devices (imsi, name, vendor, model, os, tac, registered, last_seen, received_at, source)
VALUES (?,?,?,?,?,?,?,?,?,?)
ON DUPLICATE KEY UPDATE
 name = IF(VALUES(last_seen) >= last_seen, VALUES(name), name),
 vendor = IF(VALUES(last_seen) >= last_seen, VALUES(vendor), vendor),
 model = IF(VALUES(last_seen) >= last_seen, VALUES(model), model),
 os = IF(VALUES(last_seen) >= last_seen, VALUES(os), os),
 tac = IF(VALUES(tac) <> '', VALUES(tac), tac),
 registered = VALUES(registered),
 last_seen = GREATEST(VALUES(last_seen), last_seen),
 received_at = VALUES(received_at), source = VALUES(source)`,
			d.IMSI, d.Name, d.Vendor, d.Model, d.OS, d.TAC, d.Registered, ls, now.UTC(), source); err != nil {
			return res, err
		}
		res.Stored++
		if n := tacName(d); n != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO ims_device_tacs (tac, name, vendor, model, last_seen, received_at, source) VALUES (?,?,?,?,?,?,?)
ON DUPLICATE KEY UPDATE
 name = IF(VALUES(last_seen) >= last_seen, VALUES(name), name),
 vendor = IF(VALUES(last_seen) >= last_seen, VALUES(vendor), vendor),
 model = IF(VALUES(last_seen) >= last_seen, VALUES(model), model),
 last_seen = GREATEST(VALUES(last_seen), last_seen), received_at = VALUES(received_at), source = VALUES(source)`,
				d.TAC, clipStr(n, 255), d.Vendor, d.Model, ls, now.UTC(), source); err != nil {
				return res, err
			}
			res.TACs++
		}
	}
	return res, tx.Commit()
}

// Devices lists every stored device and TAC name, newest first.
func (s SQLDeviceStore) Devices(ctx context.Context) ([]Device, []TACName, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT imsi, name, vendor, model, os, tac, registered, last_seen, received_at, source FROM ims_devices ORDER BY last_seen DESC LIMIT 20000`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	devs := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.IMSI, &d.Name, &d.Vendor, &d.Model, &d.OS, &d.TAC, &d.Registered, &d.LastSeen, &d.ReceivedAt, &d.Source); err != nil {
			return nil, nil, err
		}
		devs = append(devs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	trows, err := s.DB.QueryContext(ctx, `SELECT tac, name, vendor, model, last_seen, received_at, source FROM ims_device_tacs ORDER BY tac LIMIT 20000`)
	if err != nil {
		return nil, nil, err
	}
	defer trows.Close()
	tacs := []TACName{}
	for trows.Next() {
		var t TACName
		if err := trows.Scan(&t.TAC, &t.Name, &t.Vendor, &t.Model, &t.LastSeen, &t.ReceivedAt, &t.Source); err != nil {
			return nil, nil, err
		}
		tacs = append(tacs, t)
	}
	return devs, tacs, trows.Err()
}

// ---------------------------------------------------------------- memory

// MemDeviceStore is the in-memory store (tests).
type MemDeviceStore struct {
	mu   sync.Mutex
	devs map[string]Device
	tacs map[string]TACName
}

// PutDevices mirrors the SQL store's rules.
func (m *MemDeviceStore) PutDevices(_ context.Context, source string, in []DeviceReport, now time.Time) (DevicesResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.devs == nil {
		m.devs, m.tacs = map[string]Device{}, map[string]TACName{}
	}
	var res DevicesResult
	for _, d := range CleanDevices(in) {
		ls := d.LastSeen.UTC()
		if d.LastSeen.IsZero() {
			ls = now.UTC()
		}
		cur, had := m.devs[d.IMSI]
		nd := Device{IMSI: d.IMSI, Name: d.Name, Vendor: d.Vendor, Model: d.Model, OS: d.OS, TAC: d.TAC, Registered: d.Registered, LastSeen: ls, ReceivedAt: now.UTC(), Source: source}
		if had {
			if nd.TAC == "" {
				nd.TAC = cur.TAC
			}
			if ls.Before(cur.LastSeen) {
				nd.Name, nd.Vendor, nd.Model, nd.OS, nd.LastSeen = cur.Name, cur.Vendor, cur.Model, cur.OS, cur.LastSeen
			}
		}
		m.devs[d.IMSI] = nd
		res.Stored++
		if n := tacName(d); n != "" {
			if c, ok := m.tacs[d.TAC]; !ok || !ls.Before(c.LastSeen) {
				m.tacs[d.TAC] = TACName{TAC: d.TAC, Name: n, Vendor: d.Vendor, Model: d.Model, LastSeen: ls, ReceivedAt: now.UTC(), Source: source}
			}
			res.TACs++
		}
	}
	return res, nil
}

// Devices lists them.
func (m *MemDeviceStore) Devices(context.Context) ([]Device, []TACName, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	devs, tacs := []Device{}, []TACName{}
	for _, d := range m.devs {
		devs = append(devs, d)
	}
	for _, t := range m.tacs {
		tacs = append(tacs, t)
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].LastSeen.After(devs[j].LastSeen) })
	sort.Slice(tacs, func(i, j int) bool { return tacs[i].TAC < tacs[j].TAC })
	return devs, tacs, nil
}

// PutDevices stores the devices the linked EasyIMS reported.
func (s *Service) PutDevices(ctx context.Context, l *Link, in DevicesRequest) (*DevicesResult, error) {
	if s.d.Devices == nil {
		return nil, &Error{Status: 503, Code: "link.devices_unavailable", Detail: "the core keeps no device names"}
	}
	if len(in.Devices) > MaxDevicesPerCall {
		return nil, &Error{Status: 422, Code: "link.devices_too_many", Detail: "too many devices in one call"}
	}
	s.fillTACs(ctx, in.Devices)
	r, err := s.d.Devices.PutDevices(ctx, l.Peer.Name, in.Devices, s.now())
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// DevicesSource says where the names come from and whether they are current.
type DevicesSource struct {
	Name  string `json:"name" doc:"The EasyIMS that reports them (its name); empty before the first link"`
	Link  string `json:"link" enum:"linked,unreachable,unlinked,none" doc:"linked: reporting now; unreachable: linked but silent for over 3 minutes; unlinked: the link was removed, the last names are kept; none: never linked"`
	Stale bool   `json:"stale" doc:"True unless the link is live: the names are the last known ones"`
	Since string `json:"since,omitempty" required:"false" doc:"RFC 3339: the last heartbeat or the unlink"`
}

// DevicesView is GET /devices.
type DevicesView struct {
	Devices []Device      `json:"devices" doc:"The device per IMSI, newest first"`
	TACs    []TACName     `json:"tacs" doc:"The model each TAC was seen as"`
	Source  DevicesSource `json:"source"`
}

// DevicesView lists the stored devices with the link's state.
func (s *Service) DevicesView(ctx context.Context) (*DevicesView, error) {
	v := &DevicesView{Devices: []Device{}, TACs: []TACName{}, Source: DevicesSource{Link: "none", Stale: true}}
	if s.d.Devices != nil {
		devs, tacs, err := s.d.Devices.Devices(ctx)
		if err != nil {
			return nil, err
		}
		v.Devices, v.TACs = devs, tacs
	}
	l, err := s.active(ctx, PeerEasyIMS)
	if err != nil {
		return nil, err
	}
	if l == nil {
		if len(v.Devices) > 0 {
			v.Source.Link = "unlinked"
			v.Source.Name = v.Devices[0].Source
		}
		return v, nil
	}
	v.Source.Name, v.Source.Link, v.Source.Stale = l.Peer.Name, "linked", false
	if l.LastHeartbeatAt != nil {
		v.Source.Since = l.LastHeartbeatAt.UTC().Format(time.RFC3339)
		if s.now().Sub(*l.LastHeartbeatAt) > 3*time.Minute {
			v.Source.Link, v.Source.Stale = "unreachable", true
		}
	}
	return v, nil
}

// fillTACs gives a recognised phone whose REGISTER carried no IMEI the TAC
// of the IMEISV the core stored for its IMSI, so the model is learned for
// that TAC too. in is changed in place.
func (s *Service) fillTACs(ctx context.Context, in []DeviceReport) {
	need := false
	for _, d := range in {
		need = need || d.Recognised && d.TAC == ""
	}
	if !need || s.d.Subs == nil {
		return
	}
	items, _, err := s.d.Subs.List(ctx, subscribers.ListFilter{}, 0, MaxDevicesPerCall)
	if err != nil {
		return
	}
	tac := map[string]string{}
	for _, it := range items {
		var digits strings.Builder
		for _, r := range it.IMEISV {
			if r >= '0' && r <= '9' {
				digits.WriteRune(r)
			}
		}
		if digits.Len() >= 8 {
			tac[it.IMSI] = digits.String()[:8]
		}
	}
	for i := range in {
		if in[i].Recognised && in[i].TAC == "" {
			in[i].TAC = tac[strings.TrimSpace(in[i].IMSI)]
		}
	}
}
