package nfstatus

// Crashes on the Health page, as in EasyIMS: the systemd-coredump records
// of each NF's unit over 7 days (from the agent), and the operators'
// acknowledgements. An operator acknowledges a unit's crashes once they
// have looked at them: crashes at or before the acknowledged time no longer
// make the function a warning and still count, marked acknowledged; a
// later crash warns again. The acknowledgements are stored on their own
// (app_settings), never in the core plan, so a rollback can't bring a
// warning back.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
)

// CrashDays is how far back Health lists crashes.
const CrashDays = 7

// crashAckSetting is the app_settings row with the acknowledgements.
const crashAckSetting = "core.crash_acks"

// CrashAckNoteMax is the longest note, in characters.
const CrashAckNoteMax = 500

// ErrCrashAckInvalid wraps an acknowledgement that can't be recorded.
var ErrCrashAckInvalid = errors.New("acknowledgement refused")

// Crasher lists crashes (the agent client).
type Crasher interface {
	Crashes(ctx context.Context, days int) ([]agentapi.Crash, error)
}

// AckStore keeps the acknowledgements.
type AckStore interface {
	CrashAcks(ctx context.Context) (map[string]NFCrashAck, error)
	SaveCrashAcks(ctx context.Context, acks map[string]NFCrashAck) error
}

// NFCrashAck is an operator's acknowledgement of one unit's crashes.
type NFCrashAck struct {
	Unit    string    `json:"unit" doc:"The systemd service"`
	Through time.Time `json:"through" doc:"Crashes of the service at or before this time are acknowledged"`
	By      string    `json:"by" doc:"Who acknowledged them"`
	ByID    uint64    `json:"by_id,omitempty" required:"false" doc:"User ID of who acknowledged them"`
	At      time.Time `json:"at" doc:"When they were acknowledged"`
	Note    string    `json:"note,omitempty" required:"false" doc:"The operator's note"`
}

// NFCrashAckInput acknowledges the crashes of some units.
type NFCrashAckInput struct {
	Units   []string   `json:"units" minItems:"1" maxItems:"32" doc:"The systemd services whose crashes are acknowledged, as Health lists them (crashes.units)"`
	Through *time.Time `json:"through,omitempty" required:"false" doc:"Acknowledge the crashes at or before this time: the latest crash the operator saw (crashes.latest). Default now; a time in the future counts as now"`
	Note    string     `json:"note,omitempty" required:"false" maxLength:"500" doc:"Why the crashes need no more attention (kept with the acknowledgement and in the audit log)"`
}

// NFCrashes is a function's crashes over CrashDays.
type NFCrashes struct {
	Total        int          `json:"total" doc:"Crashes in the last 7 days"`
	Acknowledged int          `json:"acknowledged" doc:"Of those, the crashes an operator acknowledged"`
	Units        []string     `json:"units" doc:"Services with crashes nobody acknowledged yet"`
	Latest       *time.Time   `json:"latest,omitempty" required:"false" doc:"The latest crash nobody acknowledged yet"`
	Items        []NFCrash    `json:"items" doc:"The crashes, newest first (at most 20)"`
	Acks         []NFCrashAck `json:"acks" doc:"The latest acknowledgement of each of the function's services"`
}

// NFCrash is one crash.
type NFCrash struct {
	agentapi.Crash
	Acknowledged bool `json:"acknowledged" doc:"An operator acknowledged it"`
}

// CoreHealth is the Health page: the live status and each function's
// crashes.
type CoreHealth struct {
	Status *CoreStatus `json:"status"`
	// CrashesKnown is false when the agent couldn't list the crashes.
	CrashesKnown bool `json:"crashes_known"`
	// Crashes is by NF key (mme, amf …); every NF of the core has an entry.
	Crashes map[string]NFCrashes `json:"crashes"`
}

// crashCache keeps the agent's crash list for a while: it reads the
// journal, which is slower than the rest of the status.
type crashCache struct {
	mu    sync.Mutex
	at    time.Time
	items []agentapi.Crash
	err   error
}

const crashCacheTTL = 30 * time.Second

func (s *Service) crashList(ctx context.Context) ([]agentapi.Crash, error) {
	c, ok := s.agent.(Crasher)
	if !ok {
		return nil, errors.New("crashes are not available")
	}
	s.cc.mu.Lock()
	defer s.cc.mu.Unlock()
	if !s.cc.at.IsZero() && time.Since(s.cc.at) < crashCacheTTL {
		return s.cc.items, s.cc.err
	}
	items, err := c.Crashes(ctx, CrashDays)
	s.cc.at, s.cc.items, s.cc.err = time.Now(), items, err
	return items, err
}

// forgetCrashes drops the cached list (after an acknowledgement).
func (s *Service) forgetCrashes() {
	s.cc.mu.Lock()
	s.cc.at = time.Time{}
	s.cc.mu.Unlock()
}

// Health reads the live status and each function's crashes.
func (s *Service) Health(ctx context.Context) *CoreHealth {
	st := s.Status(ctx)
	out := &CoreHealth{Status: st, Crashes: map[string]NFCrashes{}}
	items, err := s.crashList(ctx)
	out.CrashesKnown = err == nil
	acks := map[string]NFCrashAck{}
	if as := s.ackStore(); as != nil {
		if a, err := as.CrashAcks(ctx); err == nil {
			acks = a
		}
	}
	for _, n := range st.NFs {
		out.Crashes[n.NF] = crashState(n.Unit, items, acks)
	}
	return out
}

func crashState(unit string, items []agentapi.Crash, acks map[string]NFCrashAck) NFCrashes {
	cs := NFCrashes{Units: []string{}, Items: []NFCrash{}, Acks: []NFCrashAck{}}
	ack, hasAck := acks[unit]
	if hasAck {
		cs.Acks = append(cs.Acks, ack)
	}
	var mine []agentapi.Crash
	for _, c := range items {
		if c.Unit == unit {
			mine = append(mine, c)
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].At.After(mine[j].At) })
	for _, c := range mine {
		acked := hasAck && !c.At.After(ack.Through)
		cs.Total++
		if acked {
			cs.Acknowledged++
		} else {
			if cs.Latest == nil || c.At.After(*cs.Latest) {
				t := c.At
				cs.Latest = &t
			}
			if !slices.Contains(cs.Units, unit) {
				cs.Units = append(cs.Units, unit)
			}
		}
		if len(cs.Items) < 20 {
			cs.Items = append(cs.Items, NFCrash{Crash: c, Acknowledged: acked})
		}
	}
	return cs
}

// AcknowledgeCrashes records that by (user id byID) acknowledged the crashes
// of in.Units through in.Through and returns the acknowledgements that
// changed.
func (s *Service) AcknowledgeCrashes(ctx context.Context, in NFCrashAckInput, by string, byID uint64) ([]NFCrashAck, error) {
	as := s.ackStore()
	if as == nil {
		return nil, errors.New("the acknowledgement store is not ready")
	}
	cur, err := as.CrashAcks(ctx)
	if err != nil {
		return nil, err
	}
	acks, err := newCrashAcks(cur, in, by, byID, time.Now())
	if err != nil {
		return nil, err
	}
	var changed []NFCrashAck
	for _, a := range acks {
		if c, ok := cur[a.Unit]; ok && c == a {
			continue
		}
		cur[a.Unit] = a
		changed = append(changed, a)
	}
	if len(changed) > 0 {
		if err := as.SaveCrashAcks(ctx, cur); err != nil {
			return nil, err
		}
	}
	s.forgetCrashes()
	return changed, nil
}

// newCrashAcks checks an acknowledgement and returns the records to store
// (an existing later acknowledgement of a unit is kept).
func newCrashAcks(cur map[string]NFCrashAck, in NFCrashAckInput, by string, byID uint64, now time.Time) ([]NFCrashAck, error) {
	if by == "" {
		return nil, fmt.Errorf("%w: no signed-in user", ErrCrashAckInvalid)
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > CrashAckNoteMax {
		return nil, fmt.Errorf("%w: the note is longer than %d characters", ErrCrashAckInvalid, CrashAckNoteMax)
	}
	if len(in.Units) == 0 {
		return nil, fmt.Errorf("%w: name the services whose crashes you acknowledge", ErrCrashAckInvalid)
	}
	through := now.UTC()
	if in.Through != nil && !in.Through.IsZero() && in.Through.Before(now) {
		through = in.Through.UTC()
	}
	known := map[string]bool{}
	for _, nf := range core.AllNFs() {
		known[core.Unit(nf)] = true
	}
	var out []NFCrashAck
	for _, u := range in.Units {
		if !known[u] {
			return nil, fmt.Errorf("%w: %q is not a network function EasyOpen5GS runs", ErrCrashAckInvalid, u)
		}
		if slices.ContainsFunc(out, func(a NFCrashAck) bool { return a.Unit == u }) {
			continue
		}
		if c, ok := cur[u]; ok && !c.Through.Before(through) {
			out = append(out, c)
			continue
		}
		out = append(out, NFCrashAck{Unit: u, Through: through, By: by, ByID: byID, At: now.UTC(), Note: note})
	}
	return out, nil
}

func (s *Service) ackStore() AckStore {
	s.hmu.Lock()
	defer s.hmu.Unlock()
	return s.acks
}

// SetAckStore sets where acknowledgements are kept (Record sets it from its
// store when that keeps them too).
func (s *Service) SetAckStore(a AckStore) {
	s.hmu.Lock()
	s.acks = a
	s.hmu.Unlock()
}

func (s sqlHistory) CrashAcks(ctx context.Context) (map[string]NFCrashAck, error) {
	out := map[string]NFCrashAck{}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE name = ?`, crashAckSetting).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("reading the crash acknowledgements: %w", err)
	}
	return out, nil
}

func (s sqlHistory) SaveCrashAcks(ctx context.Context, acks map[string]NFCrashAck) error {
	b, err := json.Marshal(acks)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO app_settings (name, value) VALUES (?, ?) ON DUPLICATE KEY UPDATE value = VALUES(value)`,
		crashAckSetting, string(b))
	return err
}
