package easydns

// The check after every change of the core's DNS manifest: a deployment,
// a zone edit, EasyIMS's publication, a hand edit of an NF file. EasyDNS
// must take the new revision (its source's accepted revision) and answer
// the records that changed at every name server. The result is kept in
// memory (Status.sync, the Records tab) and audited when it fails.

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Sync states.
const (
	SyncChecking = "checking"
	SyncOK       = "ok"
	SyncFailed   = "failed"
)

// SyncView is the last check.
type SyncView struct {
	Revision   int64      `json:"revision" doc:"The DNS manifest revision checked"`
	State      string     `json:"state" enum:"checking,ok,failed" doc:"checking: waiting for EasyDNS; ok: EasyDNS took the revision and answers every changed record; failed: see checks"`
	Changed    []string   `json:"changed" doc:"The records that changed (name and type), at most 16"`
	Checks     []Check    `json:"checks" doc:"EasyDNS took the revision; then each changed record at each name server"`
	StartedAt  time.Time  `json:"started_at"`
	AcceptedIn float64    `json:"accepted_in,omitempty" required:"false" doc:"Seconds EasyDNS took to accept the revision"`
	DoneAt     *time.Time `json:"done_at,omitempty" required:"false"`
}

type syncState struct {
	mu   sync.Mutex
	last *SyncView
	gen  int
}

// SyncWait is how long EasyDNS may take to accept a revision.
const SyncWait = 2 * time.Minute

// maxResolveNames is how many changed records a check looks up.
const maxResolveNames = 16

// syncView is the last check, copied.
func (s *Service) syncView() *SyncView {
	s.sync.mu.Lock()
	defer s.sync.mu.Unlock()
	if s.sync.last == nil {
		return nil
	}
	v := *s.sync.last
	v.Changed, v.Checks = slices.Clone(v.Changed), slices.Clone(v.Checks)
	return &v
}

func (s *Service) setSync(gen int, f func(v *SyncView)) bool {
	s.sync.mu.Lock()
	defer s.sync.mu.Unlock()
	if gen != s.sync.gen || s.sync.last == nil {
		return false // a newer revision is being checked
	}
	f(s.sync.last)
	return true
}

// SyncCheck checks that EasyDNS takes revision rev and answers the changed
// records. It returns at once when this core owns no EasyDNS; a newer
// revision supersedes a check still running.
func (s *Service) SyncCheck(ctx context.Context, rev int64, changed []LookupName) {
	if s.Owned(ctx) == nil {
		return
	}
	rec, err := s.d.Store.Load(ctx)
	if err != nil || rec == nil || rec.Source.ID == "" {
		return
	}
	if len(changed) > maxResolveNames {
		changed = changed[:maxResolveNames]
	}
	v := &SyncView{Revision: rev, State: SyncChecking, Changed: []string{}, Checks: []Check{}, StartedAt: s.now()}
	for _, c := range changed {
		v.Changed = append(v.Changed, c.Name+" "+c.Type)
	}
	s.sync.mu.Lock()
	s.sync.gen++
	gen := s.sync.gen
	s.sync.last = v
	s.sync.mu.Unlock()

	add := func(c Check) { s.setSync(gen, func(v *SyncView) { v.Checks = append(v.Checks, c) }) }
	finish := func() {
		var bad []string
		s.setSync(gen, func(v *SyncView) {
			t := s.now()
			v.DoneAt, v.State = &t, SyncOK
			for _, c := range v.Checks {
				if !c.OK {
					v.State = SyncFailed
					bad = append(bad, c.Name+": "+c.Detail)
				}
			}
		})
		if len(bad) > 0 {
			s.d.Log.Warn("easydns: a DNS change did not reach EasyDNS", "revision", rev, "checks", strings.Join(bad, "; "))
			if s.d.Audit != nil {
				s.d.Audit(ctx, "easydns.sync", "system", map[string]any{"revision": rev, "failed": bad}, fmt.Errorf("%s", strings.Join(bad, "; ")))
			}
		}
	}

	// EasyDNS takes the revision.
	deadline := s.now().Add(s.d.SyncWait)
	var acc int64
	for {
		if p, err := s.ownPair(ctx, rec); err == nil {
			var src Source
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := p.Do(cctx, Call{Method: http.MethodGet, Path: "/sources/" + url.PathEscape(rec.Source.ID), Out: &src}); err == nil {
				acc = src.AcceptedRevision
			}
			cancel()
		}
		if acc >= rev || s.now().After(deadline) || ctx.Err() != nil {
			break
		}
		if !s.setSync(gen, func(*SyncView) {}) {
			return
		}
		if sleepCtx(ctx, s.d.Poll) != nil {
			return
		}
	}
	if acc < rev {
		add(Check{Name: "revision", OK: false, Detail: fmt.Sprintf("EasyDNS has revision %d, not %d, after %s: see the source link's state and last error", acc, rev, s.d.SyncWait)})
		finish()
		return
	}
	took := s.now().Sub(v.StartedAt).Seconds()
	s.setSync(gen, func(v *SyncView) { v.AcceptedIn = took })
	add(Check{Name: "revision", OK: true, Detail: fmt.Sprintf("EasyDNS took revision %d in %.0f s", rev, took)})

	// Every changed record answers at every name server.
	for _, ns := range nameServers(rec) {
		for _, c := range changed {
			r, err := s.Lookup(ctx, LookupRequest{Name: c.Name, Type: c.Type, Server: ns.Name, NoRec: true})
			ck := Check{Name: fmt.Sprintf("%s %s at %s", c.Name, c.Type, ns.Name)}
			switch {
			case err != nil:
				ck.Detail = err.Error()
			case r.Error != "":
				ck.Detail = r.Error
			case r.Status != "NOERROR":
				ck.Detail = fmt.Sprintf("answered %s", r.Status)
			default:
				var got []string
				for _, a := range r.Answer {
					if strings.EqualFold(a.Type, c.Type) {
						got = append(got, a.Data)
						if sameData(c.Type, a.Data, c.Data) {
							ck.OK = true
						}
					}
				}
				if ck.OK {
					ck.Detail = fmt.Sprintf("answers %s", c.Data)
				} else {
					ck.Detail = fmt.Sprintf("answers %s, not %s", orText(strings.Join(got, ", "), "nothing"), c.Data)
				}
			}
			add(ck)
		}
	}
	finish()
}

// sameData compares a record's data as a lookup prints it with what the
// manifest says (addresses canonical, names without case or final dot).
func sameData(typ, got, want string) bool {
	if typ == "A" || typ == "AAAA" {
		a, e1 := netip.ParseAddr(strings.TrimSpace(got))
		b, e2 := netip.ParseAddr(strings.TrimSpace(want))
		return e1 == nil && e2 == nil && a == b
	}
	norm := func(x string) string {
		return strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(x), " ")), ".")
	}
	return norm(got) == norm(want)
}
