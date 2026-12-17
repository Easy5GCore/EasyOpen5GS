package provision

// SUCI home-network keys (TS 33.501 §6.12): the plan holds each key's
// public data (core.Site.SUCI); the private key is kept in the secret store
// as the PEM file the UDM loads (core.suci.<id>) and written to
// /etc/open5gs/hnet (0600 open5gs:open5gs) by the deployment's "Write the
// SUCI home-network keys" step. No API returns a private key.
//
// Rules:
//   - a plan always has keys: the first save of a draft (and a preview or
//     deployment of a plan without keys) generates profile A key 1 and
//     profile B key 2, so the UDM never loads the public sample keys;
//   - keys change only through the /core/suci operations, which edit the
//     draft (PUT /core/site keeps the draft's keys); a deployment makes
//     them live;
//   - a key is never overwritten: rotating is adding a key with a new ID;
//   - retiring takes a key out of the UDM (its material stays, so it can be
//     reinstated); deleting is for retired keys only, and a deployment (not
//     a rollback) then removes the file and the stored key;
//   - a rollback never loses a key: keys added since the version come back
//     retired, deleted keys stay deleted.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/paulmataruso/easyopen5gs/internal/core"
	"github.com/paulmataruso/easyopen5gs/internal/jobs"
	"github.com/paulmataruso/easyopen5gs/internal/secretstore"
	"github.com/paulmataruso/easyopen5gs/internal/suci"
)

// suciMu serialises the /core/suci draft edits.
var suciMu sync.Mutex

// suciSecret is the secret-store name of key id's PEM file.
func suciSecret(id int) string { return fmt.Sprintf("core.suci.%d", id) }

// UDMConfigPath is the UDM's configuration file.
const UDMConfigPath = "/etc/open5gs/udm.yaml"

// SUCIError is a refused /core/suci operation; Status is the HTTP status.
type SUCIError struct {
	Status int
	Msg    string
}

func (e *SUCIError) Error() string { return e.Msg }

func suciErr(status int, format string, a ...any) error {
	return &SUCIError{Status: status, Msg: fmt.Sprintf(format, a...)}
}

// storeSUCIKey keeps k's file in the secret store under id and returns
// the key's plan entry.
func (p *Provisioner) storeSUCIKey(ctx context.Context, id int, k *suci.PrivateKey, label, source string) (core.SUCIKey, error) {
	if p.secrets == nil {
		return core.SUCIKey{}, errors.New("the secret store is not available")
	}
	file, err := k.MarshalOpen5GS()
	if err != nil {
		return core.SUCIKey{}, err
	}
	desc := fmt.Sprintf("SUCI home-network private key %d (%s) for the UDM", id, k.Scheme())
	if _, err := p.secrets.Put(ctx, suciSecret(id), string(file), desc); err != nil {
		return core.SUCIKey{}, err
	}
	return core.SUCIKey{ID: id, Scheme: int(k.Scheme()), PublicKey: k.Public().Hex(), Label: strings.TrimSpace(label),
		Created: time.Now().UTC().Truncate(time.Second), Source: source}, nil
}

// ensureSUCI gives s keys when it has none: fallback's (the plan in
// force), else a new profile A key 1 and profile B key 2. It reports
// whether s changed.
func (p *Provisioner) ensureSUCI(ctx context.Context, s *core.Site, fallback *core.Site) (bool, error) {
	if len(s.SUCI.Keys) > 0 {
		return false, nil
	}
	if fallback != nil && len(fallback.SUCI.Keys) > 0 {
		s.SUCI.Keys = slices.Clone(fallback.SUCI.Keys)
		return true, nil
	}
	for _, d := range []struct {
		id int
		s  suci.Scheme
	}{{1, suci.ProfileA}, {2, suci.ProfileB}} {
		k, err := suci.Generate(d.s, nil)
		if err != nil {
			return false, err
		}
		e, err := p.storeSUCIKey(ctx, d.id, k, "Created at first setup", core.SUCISourceGenerated)
		if err != nil {
			return false, fmt.Errorf("SUCI key %d: %w", d.id, err)
		}
		s.SUCI.Keys = append(s.SUCI.Keys, e)
	}
	if p.log != nil {
		p.log.Info("generated the SUCI home-network keys (profile A key 1, profile B key 2)")
	}
	return true, nil
}

// carrySUCI replaces s's keys with the draft's (or, without a saved
// draft, the plan in force's): PUT /core/site never changes keys.
func carrySUCI(st stored, s *core.Site) {
	switch {
	case st.Saved:
		s.SUCI.Keys = slices.Clone(st.Site.SUCI.Keys)
	case st.Applied != nil:
		s.SUCI.Keys = slices.Clone(st.Applied.SUCI.Keys)
	default:
		s.SUCI.Keys = nil
	}
}

// ensureDraftSUCI gives the site about to be previewed or deployed keys
// when it has none, and keeps them in the draft (when there is a plan to
// keep them in).
func (p *Provisioner) ensureDraftSUCI(ctx context.Context, st *stored, s *core.Site) error {
	changed, err := p.ensureSUCI(ctx, s, st.Applied)
	if err != nil || !changed || (!st.Saved && st.Applied == nil) {
		return err
	}
	if st.Saved {
		st.Site.SUCI.Keys = slices.Clone(s.SUCI.Keys)
	} else {
		st.Site, st.Saved = s.Clone(), true
	}
	return p.save(ctx, *st)
}

// rollbackSUCI is the key list a rollback to target deploys: the keys in
// force, each retired or not as target had it; keys added since target
// come back retired (the UDM stops loading them, as in that version, but
// nothing is lost); keys deleted since stay deleted. A target that loads
// none of today's keys (a version from before keys were managed) keeps
// today's state.
func rollbackSUCI(target core.Site, current *core.Site) core.Site {
	if current == nil || len(current.SUCI.Keys) == 0 {
		return target
	}
	tk := map[int]core.SUCIKey{}
	for _, k := range target.SUCI.Keys {
		tk[k.ID] = k
	}
	out := make([]core.SUCIKey, 0, len(current.SUCI.Keys))
	for _, c := range current.SUCI.Keys {
		k := c
		if t, ok := tk[c.ID]; ok && t.Scheme == c.Scheme && strings.EqualFold(t.PublicKey, c.PublicKey) {
			k.Retired = t.Retired
		} else {
			k.Retired = true
		}
		out = append(out, k)
	}
	if len((core.SUCI{Keys: out}).ActiveKeys()) == 0 {
		out = slices.Clone(current.SUCI.Keys)
	}
	target.SUCI.Keys = out
	return target
}

// suciCurrent is the key list a rollback starts from: the plan in force's,
// or the draft's when the plan in force has none (an installation from
// before keys were managed).
func suciCurrent(st stored) *core.Site {
	if st.Applied != nil && len(st.Applied.SUCI.Keys) > 0 {
		return st.Applied
	}
	if st.Saved && len(st.Site.SUCI.Keys) > 0 {
		return &st.Site
	}
	return st.Applied
}

// suciProblems checks s's keys: the plan's own rules, and that each key's
// private key is stored and matches.
func (p *Provisioner) suciProblems(ctx context.Context, s core.Site) []core.Problem {
	ps := core.ValidateSUCI(s)
	for i, k := range s.SUCI.Keys {
		pem, err := p.suciPEM(ctx, k.ID)
		field := fmt.Sprintf("suci.keys[%d]", i)
		switch {
		case errors.Is(err, secretstore.ErrNotFound):
			sev := core.SeverityError
			if k.Retired {
				sev = core.SeverityWarning
			}
			ps = append(ps, core.Problem{Field: field, Severity: sev,
				Message: fmt.Sprintf("SUCI key %d: its private key is not stored (it was deleted); it can't be loaded again. Remove it from the plan.", k.ID)})
		case err != nil:
			ps = append(ps, core.Problem{Field: field, Severity: core.SeverityError, Message: fmt.Sprintf("SUCI key %d: %v", k.ID, err)})
		default:
			pk, perr := suci.ParseOpen5GS(suci.Scheme(k.Scheme), []byte(pem))
			if perr != nil || pk.Public().Hex() != strings.ToLower(k.PublicKey) {
				ps = append(ps, core.Problem{Field: field, Severity: core.SeverityError,
					Message: fmt.Sprintf("SUCI key %d: the stored private key doesn't match the plan's public key.", k.ID)})
			}
		}
	}
	return ps
}

func (p *Provisioner) suciPEM(ctx context.Context, id int) (string, error) {
	if p.secrets == nil {
		return "", errors.New("the secret store is not available")
	}
	return p.secrets.Get(ctx, suciSecret(id))
}

// suciFile is a key file a deployment writes.
type suciFile struct {
	id     int
	path   string
	exists bool // a different file is there (restored from the stored key)
}

// suciPlaceholder is what previews and diffs show for a key file.
func suciPlaceholder(k core.SUCIKey) string {
	return fmt.Sprintf("# SUCI home-network private key %d, %s.\n# Written from EasyOpen5GS's secret store; never shown.\n# Public key: %s\n",
		k.ID, suci.Scheme(k.Scheme), k.PublicKey)
}

// planSUCI works out the key files a deployment writes (each key of the
// plan, retired ones included, whose file is missing or differs from the
// stored key), lists them in the preview without their content, and
// restarts the UDM when only a key file changed.
func (p *Provisioner) planSUCI(ctx context.Context, pl *plan) error {
	keys := pl.site.SUCI.Keys
	if len(keys) == 0 || p.secrets == nil {
		return nil
	}
	paths := make([]string, 0, len(keys))
	for _, k := range keys {
		if k.Path() != "" {
			paths = append(paths, k.Path())
		}
	}
	stats, err := p.agent.StatFiles(ctx, paths)
	if err != nil {
		return err
	}
	have := map[string]agentapi.FileInfo{}
	for _, x := range stats {
		have[x.Path] = x
	}
	changed := false
	for _, k := range keys {
		path := k.Path()
		if path == "" {
			continue
		}
		pem, err := p.suciPEM(ctx, k.ID)
		if err != nil {
			continue // reported by suciProblems
		}
		pf := PreviewFile{Path: path, Language: "plaintext", Status: StatusNew, Modified: suciPlaceholder(k)}
		x := have[path]
		if x.Exists {
			pf.Original, pf.Status = pf.Modified, StatusUnchanged
			if x.SHA256 != sha256Hex(pem) {
				pf.Status = StatusChanged
				pf.Original = "# A different key file is here; it is replaced with the stored key.\n"
			}
		}
		if pf.Status != StatusUnchanged {
			pl.suci = append(pl.suci, suciFile{id: k.ID, path: path, exists: x.Exists})
			pl.changed[path] = true
			changed = true
		}
		pl.preview.Files = append(pl.preview.Files, pf)
	}
	udm := core.Unit("udm")
	if changed && slices.Contains(pl.enable, udm) {
		for i := range pl.units {
			if pl.units[i].Unit == udm && pl.units[i].Action == ActNone {
				pl.units[i] = UnitAction{Unit: udm, Action: ActRestart, Reason: "SUCI home-network key files changed"}
			}
		}
	}
	return nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// suciWriteStep writes the plan's key files (pl.suci) from the secret
// store: 0600 open5gs:open5gs, the content passed as a secret so the job
// log never holds it. Undo removes the files it created and puts back the
// ones it replaced.
func (p *Provisioner) suciWriteStep(pl *plan) jobs.Step {
	var created []string
	prev := map[string]string{} // path -> replaced content (memory only)
	return jobs.Step{Name: "Write the SUCI home-network keys", Do: func(sc *jobs.StepContext) error {
		if len(pl.suci) == 0 {
			sc.Detail(fmt.Sprintf("%d key files already in place", len(pl.site.SUCI.Keys)))
			return nil
		}
		paths := make([]string, len(pl.suci))
		for i, f := range pl.suci {
			paths[i] = f.path
		}
		stats, err := p.traced.StatFiles(sc, paths)
		if err != nil {
			return err
		}
		cur := map[string]agentapi.FileInfo{}
		for _, x := range stats {
			cur[x.Path] = x
		}
		req := agentapi.FileWriteBatchRequest{Secrets: map[string]string{}}
		for _, f := range pl.suci {
			name := suciSecret(f.id)
			pem, err := p.suciPEM(sc, f.id)
			if err != nil {
				return fmt.Errorf("SUCI key %d: %w", f.id, err)
			}
			x := cur[f.path]
			if x.Exists {
				live, err := p.traced.ReadFile(sc, f.path)
				if err != nil {
					return err
				}
				prev[f.path] = live.Content
			}
			req.Secrets[name] = pem
			req.Files = append(req.Files, agentapi.FileWrite{Path: f.path, Content: "«secret:" + name + "»", Mode: 0o600,
				Owner: "open5gs", Group: "open5gs", ExpectSHA256: x.SHA256, ExpectAbsent: !x.Exists})
		}
		if _, err := p.traced.WriteFiles(sc, req); err != nil {
			clear(prev)
			return err
		}
		ids := make([]string, 0, len(pl.suci))
		for _, f := range pl.suci {
			if _, had := prev[f.path]; !had {
				created = append(created, f.path)
			}
			ids = append(ids, fmt.Sprint(f.id))
		}
		sc.Detail(fmt.Sprintf("key files written for key %s (0600, open5gs)", strings.Join(ids, ", ")))
		return nil
	}, Undo: func(sc *jobs.StepContext) error {
		req := agentapi.FileWriteBatchRequest{Secrets: map[string]string{}}
		for _, path := range created {
			req.Files = append(req.Files, agentapi.FileWrite{Path: path, Delete: true})
		}
		i := 0
		for path, content := range prev {
			name := fmt.Sprintf("core.suci.previous.%d", i)
			i++
			req.Secrets[name] = content
			req.Files = append(req.Files, agentapi.FileWrite{Path: path, Content: "«secret:" + name + "»", Mode: 0o600, Owner: "open5gs", Group: "open5gs"})
		}
		if len(req.Files) == 0 {
			return nil
		}
		_, err := p.traced.WriteFiles(sc, req)
		clear(prev)
		return err
	}}
}

// suciCleanupStep removes, after a successful deployment (never a
// rollback), the files and stored keys of the keys the plan deleted: keys
// retired in the plan that was in force and absent from the new one.
// Failures are logged and leave the deployment standing.
func (p *Provisioner) suciCleanupStep(req DeployRequest, prev stored, pl *plan) jobs.Step {
	return jobs.Step{Name: "Remove deleted SUCI keys", Do: func(sc *jobs.StepContext) error {
		gone := deletedSUCIKeys(prev.Applied, pl.site)
		if req.Source == SourceRollback || len(gone) == 0 {
			sc.Detail("none deleted")
			return nil
		}
		var done []string
		for _, k := range gone {
			path := k.Path()
			if st, err := p.traced.StatFiles(sc, []string{path}); err == nil && len(st) == 1 && st[0].Exists {
				if _, err := p.traced.WriteFiles(sc, agentapi.FileWriteBatchRequest{Files: []agentapi.FileWrite{{Path: path, Delete: true, ExpectSHA256: st[0].SHA256}}}); err != nil {
					sc.Log.Warn(fmt.Sprintf("SUCI key %d: removing %s: %v", k.ID, path, err))
					continue
				}
			}
			if p.secrets != nil {
				if err := p.secrets.Delete(sc, suciSecret(k.ID)); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
					sc.Log.Warn(fmt.Sprintf("SUCI key %d: removing the stored key: %v", k.ID, err))
					continue
				}
			}
			done = append(done, fmt.Sprint(k.ID))
		}
		sc.Detail("deleted key " + strings.Join(done, ", "))
		return nil
	}}
}

// deletedSUCIKeys are the keys retired in before and absent from after.
func deletedSUCIKeys(before *core.Site, after core.Site) []core.SUCIKey {
	if before == nil {
		return nil
	}
	var out []core.SUCIKey
	for _, k := range before.SUCI.Keys {
		if _, still := after.SUCI.Key(k.ID); !still && k.Retired {
			out = append(out, k)
		}
	}
	return out
}

// withSUCISteps adds the key steps to a deployment: the files right after
// the configuration files, the clean-up last.
func (p *Provisioner) withSUCISteps(steps []jobs.Step, req DeployRequest, prev stored, pl *plan) []jobs.Step {
	at := min(1, len(steps)) // before the services start, whatever the step names
	for i, s := range steps {
		if s.Name == "Write configuration files" {
			at = i + 1
			break
		}
	}
	steps = slices.Insert(steps, at, p.suciWriteStep(pl))
	return append(steps, p.suciCleanupStep(req, prev, pl))
}

// ---------------------------------------------------------------- the API

// SUCIKeyView is a key as the SUCI keys page shows it.
type SUCIKeyView struct {
	core.SUCIKey
	Profile               string `json:"profile" enum:"A,B" doc:"ECIES profile"`
	Curve                 string `json:"curve" doc:"X25519 (profile A) or secp256r1 (profile B)"`
	PublicKeyUncompressed string `json:"public_key_uncompressed,omitempty" required:"false" doc:"Profile B only: the uncompressed point 04||X||Y (65 bytes)"`
	PublicKeyPEM          string `json:"public_key_pem" doc:"The public key as PEM (SubjectPublicKeyInfo)"`
	Fingerprint           string `json:"fingerprint" doc:"First 8 bytes of SHA-256 over the hex public key"`
	Path                  string `json:"path" doc:"The key file the UDM reads"`
	// Status compares the draft with the plan in force.
	Status string `json:"status" enum:"active,new,retiring,retired,reinstating,deleting" doc:"active: the UDM loads it; new: loaded after the next deployment; retiring/reinstating: the next deployment stops/starts loading it; retired: stored, not loaded; deleting: the next deployment deletes it for good"`
	// InForce: the plan in force has the key and the UDM loads it.
	InForce bool `json:"in_force" doc:"The deployed UDM loads this key"`
	Stored  bool `json:"stored" doc:"Its private key is in the secret store"`
	// Published names a sample key whose private half is public.
	Published string `json:"published,omitempty" required:"false" doc:"Set when this is a published sample key (anyone can de-conceal with it)"`
}

// SUCILiveKey is one hnet entry of the live udm.yaml.
type SUCILiveKey struct {
	ID        int    `json:"id"`
	Scheme    int    `json:"scheme"`
	Path      string `json:"path"`
	Loads     bool   `json:"loads" doc:"The file exists and is in the format the UDM loads"`
	PublicKey string `json:"public_key,omitempty" required:"false" doc:"The file's public key (hex) when it loads"`
	Published string `json:"published,omitempty" required:"false" doc:"Set when the file is a published sample key"`
	Planned   bool   `json:"planned" doc:"The plan has this key (same ID and public key)"`
}

// SUCILive is what the UDM is configured with right now.
type SUCILive struct {
	Keys []SUCILiveKey `json:"keys"`
	// PublishedInUse: the UDM loads a key whose private half is public.
	PublishedInUse bool   `json:"published_in_use" doc:"The UDM loads a published sample key: anyone can de-conceal those SUCIs. Deploy to replace it"`
	Error          string `json:"error,omitempty" required:"false" doc:"Why the live configuration couldn't be read"`
}

// SUCIState is the SUCI keys page.
type SUCIState struct {
	Keys []SUCIKeyView `json:"keys"`
	// HasPlan is false before the core plan was saved or deployed.
	HasPlan  bool `json:"has_plan" doc:"A core plan exists (keys can be managed)"`
	Deployed bool `json:"deployed" doc:"The core was deployed"`
	// DraftDiffers: the draft's keys differ from the plan in force.
	DraftDiffers bool `json:"draft_differs" doc:"The draft's keys differ from the deployed ones: review and deploy to apply"`
	// OtherChanges: the draft holds undeployed changes outside the keys.
	OtherChanges bool           `json:"other_changes" doc:"The core draft also holds other undeployed changes (Core setup): deploying applies them too"`
	Problems     []core.Problem `json:"problems" doc:"The draft's key problems"`
	Live         SUCILive       `json:"live"`
	// SIMKey is the key to program into new SIMs.
	SIMKey *SUCIKeyView `json:"sim_key" doc:"The key new SIMs should use: the newest key the deployed UDM loads (null: none yet)"`
	// NextID is the lowest free key ID.
	NextID           int    `json:"next_id" doc:"The lowest free key ID (0: none left)"`
	RoutingIndicator string `json:"routing_indicator" doc:"The routing indicator SIMs carry (TS 23.003 §2.2B); Open5GS doesn't route on it"`
	Has5G            bool   `json:"has_5g" doc:"The plan's core type includes 5G (the UDM uses the keys)"`
}

// suciPlan is the draft and the plan in force for the /core/suci operations.
func (p *Provisioner) suciPlan(ctx context.Context) (stored, *core.Site, error) {
	st, _, err := p.load(ctx)
	if err != nil {
		return stored{}, nil, err
	}
	switch {
	case st.Saved:
		d := st.Site.Clone()
		return st, &d, nil
	case st.Applied != nil:
		d := st.Applied.Clone()
		return st, &d, nil
	}
	return st, nil, nil
}

// SUCI returns the keys page.
func (p *Provisioner) SUCI(ctx context.Context) (*SUCIState, error) {
	st, draft, err := p.suciPlan(ctx)
	if err != nil {
		return nil, err
	}
	out := &SUCIState{Keys: []SUCIKeyView{}, Problems: []core.Problem{}, Deployed: st.Deployed, HasPlan: draft != nil,
		RoutingIndicator: suci.DefaultRoutingIndicator, Live: p.suciLive(ctx, draft)}
	out.Live.Keys = nonNil(out.Live.Keys)
	if draft == nil {
		out.NextID = suci.MinID
		return out, nil
	}
	stored := map[int]bool{}
	if p.secrets != nil {
		if ms, err := p.secrets.List(ctx); err == nil {
			for _, m := range ms {
				var id int
				if _, err := fmt.Sscanf(m.Name, "core.suci.%d", &id); err == nil && m.Name == suciSecret(id) {
					stored[id] = true
				}
			}
		}
	}
	suciView(out, st, draft, stored)
	out.Problems = nonNil(p.suciProblems(ctx, *draft))
	return out, nil
}

// suciView fills the keys and their status: the draft against the plan in
// force (stored: the IDs whose private key is in the secret store).
func suciView(out *SUCIState, st stored, draft *core.Site, stored map[int]bool) {
	out.Has5G = draft.CoreType == core.Core5G || draft.CoreType == core.CoreBoth
	var applied core.SUCI
	if st.Applied != nil {
		applied = st.Applied.SUCI
	}
	for _, k := range draft.SUCI.Keys {
		a, inApplied := applied.Key(k.ID)
		v := keyView(k, stored[k.ID])
		v.InForce = st.Deployed && inApplied && !a.Retired && a.PublicKey == k.PublicKey
		switch {
		case !k.Retired && v.InForce:
			v.Status = "active"
		case !k.Retired && inApplied && a.Retired:
			v.Status = "reinstating"
		case !k.Retired:
			v.Status = "new"
		case v.InForce:
			v.Status = "retiring"
		default:
			v.Status = "retired"
		}
		out.Keys = append(out.Keys, v)
	}
	for _, a := range applied.Keys {
		if _, ok := draft.SUCI.Key(a.ID); !ok {
			v := keyView(a, stored[a.ID])
			v.Status = "deleting"
			out.Keys = append(out.Keys, v)
		}
	}
	sort.Slice(out.Keys, func(i, j int) bool { return out.Keys[i].ID < out.Keys[j].ID })
	if st.Applied != nil {
		out.DraftDiffers = !sameSUCI(draft.SUCI, applied)
		rest := draft.Clone()
		rest.SUCI = st.Applied.Clone().SUCI
		out.OtherChanges = st.Saved && !sameSite(rest, *st.Applied)
	} else {
		out.DraftDiffers = len(draft.SUCI.Keys) > 0
		out.OtherChanges = st.Saved
	}
	if k := simKey(out.Keys); k != nil {
		out.SIMKey = k
	}
	out.NextID = nextSUCIID(draft, st.Applied)
}

func keyView(k core.SUCIKey, stored bool) SUCIKeyView {
	sc := suci.Scheme(k.Scheme)
	v := SUCIKeyView{SUCIKey: k, Profile: sc.Letter(), Curve: sc.Curve(), Path: k.Path(), Stored: stored}
	if pub := k.Public(); !pub.IsZero() {
		v.PublicKey = pub.Hex()
		v.PublicKeyUncompressed = pub.UncompressedHex()
		v.PublicKeyPEM = pub.PEM()
		v.Fingerprint = pub.Fingerprint()
		v.Published, _ = suci.PublishedKey(pub)
	}
	return v
}

// simKey is the newest key the deployed UDM loads (ties: the higher ID).
func simKey(keys []SUCIKeyView) *SUCIKeyView {
	var best *SUCIKeyView
	for i := range keys {
		k := &keys[i]
		if !k.InForce || k.Retired || k.Published != "" {
			continue
		}
		if best == nil || k.Created.After(best.Created) || (k.Created.Equal(best.Created) && k.ID > best.ID) {
			best = k
		}
	}
	if best == nil {
		return nil
	}
	c := *best
	return &c
}

// simKeys are the keys a SIM should carry, best first: the keys the
// deployed UDM loads, newest first.
func simKeys(keys []SUCIKeyView) []SUCIKeyView {
	var out []SUCIKeyView
	for _, k := range keys {
		if k.InForce && !k.Retired && k.Published == "" {
			out = append(out, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

func sameSUCI(a, b core.SUCI) bool {
	if len(a.Keys) != len(b.Keys) {
		return false
	}
	for i := range a.Keys {
		x, y := a.Keys[i], b.Keys[i]
		if x.ID != y.ID || x.Scheme != y.Scheme || !strings.EqualFold(x.PublicKey, y.PublicKey) || x.Retired != y.Retired || x.Label != y.Label {
			return false
		}
	}
	return true
}

// nextSUCIID is the lowest ID neither the draft nor the plan in force
// uses (0: none left).
func nextSUCIID(draft *core.Site, applied *core.Site) int {
	for id := suci.MinID; id <= suci.MaxID; id++ {
		if !suciIDTaken(id, draft, applied) {
			return id
		}
	}
	return 0
}

func suciIDTaken(id int, sites ...*core.Site) bool {
	for _, s := range sites {
		if s == nil {
			continue
		}
		if _, ok := s.SUCI.Key(id); ok {
			return true
		}
	}
	return false
}

// suciLive reads the hnet list of the live udm.yaml and checks each file.
// Key files are read here, inside this process, and only their public
// halves are kept.
func (p *Provisioner) suciLive(ctx context.Context, plan *core.Site) SUCILive {
	out := SUCILive{Keys: []SUCILiveKey{}}
	f, err := p.agent.ReadFile(ctx, UDMConfigPath)
	if err != nil || f == nil || !f.Exists {
		if err != nil && !agentapi.IsCode(err, "not_found") {
			out.Error = err.Error()
		}
		return out
	}
	var doc struct {
		UDM struct {
			HNet []struct {
				ID     int    `yaml:"id"`
				Scheme int    `yaml:"scheme"`
				Key    string `yaml:"key"`
			} `yaml:"hnet"`
		} `yaml:"udm"`
	}
	if err := yaml.Unmarshal([]byte(f.Content), &doc); err != nil {
		out.Error = "udm.yaml: " + err.Error()
		return out
	}
	for _, h := range doc.UDM.HNet {
		lk := SUCILiveKey{ID: h.ID, Scheme: h.Scheme, Path: h.Key}
		sc := suci.Scheme(h.Scheme)
		if h.Key != "" && sc.Valid() {
			if kf, err := p.agent.ReadFile(ctx, h.Key); err == nil && kf.Exists {
				if k, err := suci.ParseOpen5GS(sc, []byte(kf.Content)); err == nil {
					pub := k.Public()
					lk.Loads, lk.PublicKey = true, pub.Hex()
					lk.Published, _ = suci.PublishedKey(pub)
				}
				kf.Content = ""
			}
		}
		if plan != nil {
			if pk, ok := plan.SUCI.Key(h.ID); ok && lk.PublicKey != "" && strings.EqualFold(pk.PublicKey, lk.PublicKey) {
				lk.Planned = true
			}
		}
		if lk.Published != "" {
			out.PublishedInUse = true
		}
		out.Keys = append(out.Keys, lk)
	}
	return out
}

// editSUCI applies fn to the draft's keys and saves the draft.
func (p *Provisioner) editSUCI(ctx context.Context, fn func(st stored, draft *core.Site) error) (*SUCIState, error) {
	suciMu.Lock()
	defer suciMu.Unlock()
	st, draft, err := p.suciPlan(ctx)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, suciErr(409, "Set up the core first (Core setup): the keys are part of the core plan.")
	}
	if err := fn(st, draft); err != nil {
		return nil, err
	}
	st.Site, st.Saved = *draft, true
	if err := p.save(ctx, st); err != nil {
		return nil, err
	}
	return p.SUCI(ctx)
}

// pickSUCIID checks a requested ID, or picks the next free one.
func pickSUCIID(id int, st stored, draft *core.Site) (int, error) {
	if id == 0 {
		if id = nextSUCIID(draft, st.Applied); id == 0 {
			return 0, suciErr(409, "All 254 key IDs are in use: delete a retired key first.")
		}
		return id, nil
	}
	if !suci.ValidID(id) {
		return 0, suciErr(422, "Key ID %d is out of range: Open5GS accepts 1 to 254.", id)
	}
	if suciIDTaken(id, draft, st.Applied) {
		return 0, suciErr(409, "Key ID %d is in use: a key is never replaced (SIMs may carry it). Pick another ID.", id)
	}
	return id, nil
}

// GenerateSUCIKey adds a new key to the draft. id 0 picks the lowest free
// ID.
func (p *Provisioner) GenerateSUCIKey(ctx context.Context, scheme, id int, label string) (*SUCIState, int, error) {
	var got int
	st, err := p.editSUCI(ctx, func(st stored, draft *core.Site) error {
		sc := suci.Scheme(scheme)
		if !sc.Valid() {
			return suciErr(422, "Scheme must be 1 (profile A) or 2 (profile B).")
		}
		var err error
		if got, err = pickSUCIID(id, st, draft); err != nil {
			return err
		}
		k, err := suci.Generate(sc, nil)
		if err != nil {
			return err
		}
		e, err := p.storeSUCIKey(ctx, got, k, label, core.SUCISourceGenerated)
		if err != nil {
			return err
		}
		draft.SUCI.Keys = append(draft.SUCI.Keys, e)
		return nil
	})
	return st, got, err
}

// ImportSUCIKey adds an operator's key to the draft (PEM or raw hex;
// scheme 0 takes the PEM key's curve).
func (p *Provisioner) ImportSUCIKey(ctx context.Context, scheme, id int, label, private string) (*SUCIState, int, error) {
	var got int
	st, err := p.editSUCI(ctx, func(st stored, draft *core.Site) error {
		k, err := suci.ParseImport(suci.Scheme(scheme), private)
		if err != nil {
			return suciErr(422, "%s", err.Error())
		}
		for _, x := range draft.SUCI.Keys {
			if strings.EqualFold(x.PublicKey, k.Public().Hex()) {
				return suciErr(409, "This key is already in the plan as key %d.", x.ID)
			}
		}
		if got, err = pickSUCIID(id, st, draft); err != nil {
			return err
		}
		e, err := p.storeSUCIKey(ctx, got, k, label, core.SUCISourceImported)
		if err != nil {
			return err
		}
		draft.SUCI.Keys = append(draft.SUCI.Keys, e)
		return nil
	})
	return st, got, err
}

// draftKey finds key id in the draft.
func draftKey(draft *core.Site, id int) (*core.SUCIKey, error) {
	for i := range draft.SUCI.Keys {
		if draft.SUCI.Keys[i].ID == id {
			return &draft.SUCI.Keys[i], nil
		}
	}
	return nil, suciErr(404, "Key %d is not in the plan.", id)
}

// RetireSUCIKey marks a key retired in the draft: once deployed, the UDM
// stops loading it and SIMs still using it can't register on 5G.
func (p *Provisioner) RetireSUCIKey(ctx context.Context, id int) (*SUCIState, error) {
	return p.editSUCI(ctx, func(_ stored, draft *core.Site) error {
		k, err := draftKey(draft, id)
		if err != nil {
			return err
		}
		if k.Retired {
			return nil
		}
		has5G := draft.CoreType == core.Core5G || draft.CoreType == core.CoreBoth
		if has5G && len(draft.SUCI.ActiveKeys()) == 1 {
			return suciErr(409, "Key %d is the last key the UDM loads: generate its replacement first.", id)
		}
		k.Retired = true
		return nil
	})
}

// ReinstateSUCIKey loads a retired key again (its private key must still
// be stored).
func (p *Provisioner) ReinstateSUCIKey(ctx context.Context, id int) (*SUCIState, error) {
	return p.editSUCI(ctx, func(_ stored, draft *core.Site) error {
		k, err := draftKey(draft, id)
		if err != nil {
			return err
		}
		if !k.Retired {
			return nil
		}
		if _, err := p.suciPEM(ctx, id); err != nil {
			return suciErr(409, "Key %d can't be reinstated: its private key is no longer stored.", id)
		}
		if name, bad := suci.PublishedKey(k.Public()); bad {
			return suciErr(409, "Key %d is %s: its private key is public.", id, name)
		}
		k.Retired = false
		return nil
	})
}

// LabelSUCIKey sets a key's note.
func (p *Provisioner) LabelSUCIKey(ctx context.Context, id int, label string) (*SUCIState, error) {
	return p.editSUCI(ctx, func(_ stored, draft *core.Site) error {
		k, err := draftKey(draft, id)
		if err != nil {
			return err
		}
		k.Label = strings.TrimSpace(label)
		return nil
	})
}

// DeleteSUCIKey removes a retired key from the draft. A key that was never
// deployed is deleted at once; a deployed one is deleted (file and stored
// key) by the next deployment, which needs the retirement deployed first.
func (p *Provisioner) DeleteSUCIKey(ctx context.Context, id int) (*SUCIState, error) {
	return p.editSUCI(ctx, func(st stored, draft *core.Site) error {
		k, err := draftKey(draft, id)
		if err != nil {
			return err
		}
		if !k.Retired {
			return suciErr(409, "Retire key %d first: only a retired key can be deleted.", id)
		}
		var applied *core.SUCIKey
		if st.Applied != nil {
			if a, ok := st.Applied.SUCI.Key(id); ok {
				applied = &a
			}
		}
		if applied != nil && !applied.Retired {
			return suciErr(409, "The deployed UDM still loads key %d: deploy its retirement first, then delete it.", id)
		}
		draft.SUCI.Keys = slices.DeleteFunc(draft.SUCI.Keys, func(x core.SUCIKey) bool { return x.ID == id })
		if applied == nil && p.secrets != nil {
			if err := p.secrets.Delete(ctx, suciSecret(id)); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
				return err
			}
		}
		return nil
	})
}

// DiscardSUCI puts the deployed keys back in the draft; keys that were
// never deployed are deleted.
func (p *Provisioner) DiscardSUCI(ctx context.Context) (*SUCIState, error) {
	return p.editSUCI(ctx, func(st stored, draft *core.Site) error {
		if st.Applied == nil {
			return suciErr(409, "Nothing deployed to go back to.")
		}
		for _, k := range draft.SUCI.Keys {
			if _, ok := st.Applied.SUCI.Key(k.ID); !ok && p.secrets != nil {
				if err := p.secrets.Delete(ctx, suciSecret(k.ID)); err != nil && !errors.Is(err, secretstore.ErrNotFound) {
					return err
				}
			}
		}
		draft.SUCI.Keys = slices.Clone(st.Applied.SUCI.Keys)
		return nil
	})
}

// EnsureSUCIKeys generates the first keys when the plan has none.
func (p *Provisioner) EnsureSUCIKeys(ctx context.Context) (*SUCIState, error) {
	return p.editSUCI(ctx, func(st stored, draft *core.Site) error {
		_, err := p.ensureSUCI(ctx, draft, st.Applied)
		return err
	})
}

// SUCISIMData is what a SIM needs to conceal its SUPI with one key (or,
// for SIMDataAll, with every key the UDM loads). Public data only.
type SUCISIMData struct {
	Keys []SUCIKeyView `json:"keys" doc:"The keys, highest priority first"`
	// EFSUCICalcInfo is TS 31.102 EF.SUCI_Calc_Info in pySim's JSON.
	EFSUCICalcInfo suci.CalcInfo `json:"ef_suci_calc_info" doc:"EF.SUCI_Calc_Info (TS 31.102 §4.4.11.8) as pySim's JSON (pySim-shell update_binary_decoded)"`
	// EFSUCICalcInfoHex is the same file as BER-TLV hex.
	EFSUCICalcInfoHex string `json:"ef_suci_calc_info_hex" doc:"The same file's content as BER-TLV hex (pad the rest of the file with FF)"`
	RoutingIndicator  string `json:"routing_indicator" doc:"EF.Routing_Indicator (TS 31.102 §4.4.11.11): 1-4 digits"`
	// UERANSIM is the ue.yaml fields for the first key.
	UERANSIM *suci.UERANSIM `json:"ueransim" doc:"The UERANSIM ue.yaml fields for the first key (null: no key)"`
	Warnings []string       `json:"warnings" doc:"Why a SIM shouldn't be programmed with this yet"`
}

// SIMData is the SIM data for key id; id 0 gives every key the deployed
// UDM loads, newest first.
func (p *Provisioner) SIMData(ctx context.Context, id int) (*SUCISIMData, error) {
	st, err := p.SUCI(ctx)
	if err != nil {
		return nil, err
	}
	out := &SUCISIMData{Keys: []SUCIKeyView{}, RoutingIndicator: suci.DefaultRoutingIndicator, Warnings: []string{}}
	if id == 0 {
		out.Keys = append(out.Keys, simKeys(st.Keys)...)
		if len(out.Keys) == 0 {
			out.Warnings = append(out.Warnings, "The deployed UDM loads none of the plan's keys yet: deploy first.")
		}
	} else {
		i := slices.IndexFunc(st.Keys, func(k SUCIKeyView) bool { return k.ID == id })
		if i < 0 {
			return nil, suciErr(404, "Key %d is not in the plan.", id)
		}
		k := st.Keys[i]
		out.Keys = append(out.Keys, k)
		switch {
		case k.Published != "":
			out.Warnings = append(out.Warnings, fmt.Sprintf("Key %d is %s: never program it into SIMs.", id, k.Published))
		case k.Retired || k.Status == "deleting":
			out.Warnings = append(out.Warnings, fmt.Sprintf("Key %d is retired: the UDM doesn't load it, so SIMs carrying it can't register on 5G.", id))
		case !k.InForce:
			out.Warnings = append(out.Warnings, fmt.Sprintf("Key %d is not deployed yet: SIMs carrying it can't register on 5G until it is.", id))
		}
	}
	refs := make([]suci.KeyRef, 0, len(out.Keys))
	for _, k := range out.Keys {
		refs = append(refs, suci.KeyRef{ID: k.ID, Key: k.Public()})
	}
	out.EFSUCICalcInfo = suci.NewCalcInfo(refs)
	h, err := out.EFSUCICalcInfo.Hex()
	if err != nil {
		return nil, err
	}
	out.EFSUCICalcInfoHex = h
	if len(refs) > 0 {
		u := suci.NewUERANSIM(refs[0].ID, refs[0].Key)
		out.UERANSIM = &u
	}
	return out, nil
}
