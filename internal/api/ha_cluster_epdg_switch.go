package api

// The ePDG pair's switchover from the core, and the Wi-Fi gateway's
// (EasyAGW) the same way: their controller (EasyCore-HA cmd/easycore-ha)
// serves a signed POST /ha/switchover beside its public, read-only GET
// /ha/role (plain HTTP, TCP 7846). The key is the switchover key, derived
// from the pair key (EasyCore-HA signedreq.DeriveKey): both nodes derive it
// from the pair key they share, and the operator, or EasyManager, gives it
// to the core once (easycore-ha switchover-key prints it; PUT
// /ha/cluster/epdg/switchover-key, PUT /ha/cluster/agw/switchover-key keep
// it in the core's secret store). It opens that one call and nothing else,
// and the pair key cannot be recovered from it.
//
// A request carries X-EasyCore-Time (Unix seconds; the ePDG refuses more
// than 60 s off), X-EasyCore-Nonce (16 random bytes, hex; refused when seen
// before) and X-EasyCore-Signature, v1=hex(HMAC-SHA256(key, "easycore-ha
// switchover request v1\n" + method + "\n" + path + "\n" + time + "\n" +
// nonce + "\n" + hex(SHA-256(body)))). Every answer is signed back over
// "easycore-ha switchover reply v1\n" + nonce + "\n" + status + "\n" +
// hex(SHA-256(body)); an answer without a good signature is not believed.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/audit"
	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/cluster"
	"github.com/Easy5GCore/EasyOpen5GS/internal/secretstore"
)

// epdgKeySecret names the ePDG switchover key in the secret store.
const epdgKeySecret = "ha.cluster.epdg.switchover_key"

const (
	epdgKeyIDContext  = "easycore-ha switchover key id v1"
	epdgRequestMAC    = "easycore-ha switchover request v1"
	epdgReplyMAC      = "easycore-ha switchover reply v1"
	epdgSwitchPath    = "/ha/switchover"
	epdgSwitchTimeout = 10 * time.Second
)

// secretKV is the part of the secret store the ePDG key needs.
type secretKV interface {
	Get(ctx context.Context, name string) (string, error)
	Put(ctx context.Context, name, value, description string) (bool, error)
	Delete(ctx context.Context, name string) error
}

func (s *Server) secretStore() secretKV {
	if s.secrets != nil {
		return s.secrets
	}
	if s.d.Secrets != nil {
		return s.d.Secrets
	}
	return nil
}

// epdgKeyID names a switchover key as the controller's role does (16 hex).
func epdgKeyID(key []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(epdgKeyIDContext))
	return hex.EncodeToString(m.Sum(nil))[:16]
}

// epdgKey is the stored ePDG switchover key.
func (s *Server) epdgKey(ctx context.Context) ([]byte, error) { return s.roleKey(ctx, epdgSpec) }

// roleKey is a pair's stored switchover key.
func (s *Server) roleKey(ctx context.Context, sp rolePairSpec) ([]byte, error) {
	notSet := fmt.Errorf("the %s switchover key is not set", sp.word)
	st := s.secretStore()
	if st == nil {
		return nil, notSet
	}
	v, err := st.Get(ctx, sp.keySecret)
	if errors.Is(err, secretstore.ErrNotFound) {
		return nil, notSet
	}
	if err != nil {
		return nil, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(v))
	if err != nil || len(k) != 32 {
		return nil, fmt.Errorf("the stored %s switchover key is unreadable: set it again", sp.word)
	}
	return k, nil
}

func epdgDigest(b []byte) string {
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}

func epdgRequestSig(key []byte, method, path, ts, nonce string, body []byte) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "%s\n%s\n%s\n%s\n%s\n%s", epdgRequestMAC, method, path, ts, nonce, epdgDigest(body))
	return "v1=" + hex.EncodeToString(m.Sum(nil))
}

func epdgReplySig(key []byte, nonce string, status int, body []byte) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "%s\n%s\n%d\n%s", epdgReplyMAC, nonce, status, epdgDigest(body))
	return "v1=" + hex.EncodeToString(m.Sum(nil))
}

// epdgSwitchBody is the controller's POST /ha/switchover.
type epdgSwitchBody struct {
	Node   string `json:"node"`
	User   string `json:"user"`
	Origin string `json:"origin"`
	Via    string `json:"via"`
}

// epdgSwitchReply is its answer.
type epdgSwitchReply struct {
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason"`
	Code     string `json:"code"`
	Node     string `json:"node"`
	Role     string `json:"role"`
}

// epdgClient sends the signed calls (tests replace it).
var epdgClient = &http.Client{Timeout: epdgSwitchTimeout}

// epdgCall sends one signed switchover to target (host:port) and checks
// the answer's signature; word names the pair in the error.
func epdgCall(ctx context.Context, word, target string, key []byte, in epdgSwitchBody, now time.Time) (int, *epdgSwitchReply, error) {
	body, _ := json.Marshal(in)
	nonce := randomHex(16)
	ts := strconv.FormatInt(now.Unix(), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+target+epdgSwitchPath, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-EasyCore-Time", ts)
	req.Header.Set("X-EasyCore-Nonce", nonce)
	req.Header.Set("X-EasyCore-Signature", epdgRequestSig(key, http.MethodPost, epdgSwitchPath, ts, nonce, body))
	resp, err := epdgClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return 0, nil, err
	}
	if !hmac.Equal([]byte(resp.Header.Get("X-EasyCore-Signature")), []byte(epdgReplySig(key, nonce, resp.StatusCode, raw))) {
		return resp.StatusCode, nil, fmt.Errorf("HTTP %d, not signed with the switchover key (an older %s controller, or not the %s)", resp.StatusCode, word, word)
	}
	var r epdgSwitchReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return resp.StatusCode, nil, fmt.Errorf("HTTP %d: unreadable answer", resp.StatusCode)
	}
	return resp.StatusCode, &r, nil
}

// switchTargets are the configured nodes' host:port, the active one first.
func (sp rolePairSpec) switchTargets(ctx context.Context, nodes []string) ([]string, []roleAnswer) {
	targets := roleTargets(nodes)
	if len(targets) == 0 {
		return nil, nil
	}
	answers := sp.poll(ctx, targets)
	ordered := []string{}
	for _, a := range answers {
		if a.role != nil && a.role.Role == "active" {
			ordered = append(ordered, a.target)
		}
	}
	for _, t := range targets {
		if !slices.Contains(ordered, t) {
			ordered = append(ordered, t)
		}
	}
	return ordered, answers
}

// epdgSwitch is whether this core can switch the ePDG pair (p) now.
func (s *Server) epdgSwitch(ctx context.Context, p cluster.Pair) cluster.Switch {
	return s.epdgSwitchFrom(ctx, s.epdgSettings(ctx), p)
}

func (s *Server) epdgSwitchFrom(ctx context.Context, cfg ClusterEPDGSettings, p cluster.Pair) cluster.Switch {
	return s.roleSwitch(ctx, epdgSpec, cfg.Nodes, p)
}

// roleSwitch is whether this core can switch the pair p (read from its
// nodes' role) now.
func (s *Server) roleSwitch(ctx context.Context, sp rolePairSpec, nodes []string, p cluster.Pair) cluster.Switch {
	targets, answers := sp.switchTargets(ctx, nodes)
	if len(targets) == 0 {
		return cluster.NoSwitch(sp.title + " Nodes Not Set")
	}
	var answered, signed []*pairRole
	for _, a := range answers {
		if a.role != nil {
			answered = append(answered, a.role)
			if a.role.Switchover != nil && a.role.Switchover.Signed >= 1 {
				signed = append(signed, a.role)
			}
		}
	}
	if len(answered) == 0 {
		return cluster.NoSwitch(sp.title + " Not Answering")
	}
	if !p.Paired {
		return cluster.NoSwitch(cluster.SwitchSingle)
	}
	key, err := s.roleKey(ctx, sp)
	if err != nil {
		return cluster.NoSwitch(sp.title + " Switchover Key Not Set")
	}
	if len(signed) == 0 {
		return cluster.NoSwitch(sp.title + " Too Old To Switch")
	}
	id := epdgKeyID(key)
	for _, r := range signed {
		if r.Switchover.KeyID == id {
			return cluster.CanSwitch()
		}
	}
	return cluster.NoSwitch(sp.title + " Switchover Key Does Not Match")
}

// switchEPDG sends the signed switchover to the active ePDG node (and to the
// other one when the first is not active).
func (s *Server) switchEPDG(ctx context.Context, req switchReq) (*HASwitchoverResult, error) {
	return s.switchEPDGFrom(ctx, s.epdgSettings(ctx), req)
}

func (s *Server) switchEPDGFrom(ctx context.Context, cfg ClusterEPDGSettings, req switchReq) (*HASwitchoverResult, error) {
	return s.switchRole(ctx, epdgSpec, cfg.Nodes, req)
}

// switchRole sends the signed switchover to the pair's active node (and to
// the other one when the first is not active).
func (s *Server) switchRole(ctx context.Context, sp rolePairSpec, nodes []string, req switchReq) (*HASwitchoverResult, error) {
	key, err := s.roleKey(ctx, sp)
	if err != nil {
		return nil, switchErr(http.StatusConflict, "%v: run easycore-ha switchover-key on %s %s node and PUT %s/switchover-key", err, sp.an, sp.word, sp.path)
	}
	targets, _ := sp.switchTargets(ctx, nodes)
	if len(targets) == 0 {
		return nil, switchErr(http.StatusConflict, "the %s nodes' management addresses are not set (PUT %s)", sp.word, sp.path)
	}
	in := epdgSwitchBody{Node: req.Node, User: req.User, Origin: req.Origin, Via: "EasyOpen5GS " + thisHost()}
	var why []string
	for _, t := range targets {
		status, r, err := epdgCall(ctx, sp.word, t, key, in, time.Now())
		if err != nil && status == http.StatusUnauthorized {
			// Refused, and the answer is not under our key either: the
			// core's key is not this pair's.
			return nil, switchErr(http.StatusBadGateway, "the %s refused the signature and its answer is not under the core's key: the core's switchover key is not this pair's (run easycore-ha switchover-key and set it again)", sp.word)
		}
		if err != nil {
			why = append(why, t+": "+err.Error())
			continue
		}
		switch {
		case status == http.StatusOK && r.Code == "already_active":
			return &HASwitchoverResult{Accepted: false, Reason: "already active"}, nil
		case status == http.StatusOK && r.Accepted:
			return &HASwitchoverResult{Accepted: true, Reason: r.Reason}, nil
		case status == http.StatusConflict && r.Code == "not_active":
			why = append(why, t+": "+r.Reason)
			continue
		case status == http.StatusConflict:
			return nil, switchErr(http.StatusConflict, "the %s refused: %s", sp.word, r.Reason)
		case status == http.StatusUnauthorized:
			return nil, switchErr(http.StatusBadGateway, "the %s refused the signature: %s (is the core's switchover key the pair's current one?)", sp.word, r.Reason)
		case status == http.StatusServiceUnavailable:
			return nil, switchErr(http.StatusServiceUnavailable, "the %s controller is busy: %s", sp.word, r.Reason)
		default:
			return nil, switchErr(http.StatusBadGateway, "the %s answered %d: %s", sp.word, status, r.Reason)
		}
	}
	return nil, switchErr(http.StatusBadGateway, "no active %s node took the switchover: %s", sp.word, strings.Join(why, "; "))
}

// ------------------------------------------------------------ settings

// EPDGKeyInfo says whether the core holds the ePDG switchover key.
type EPDGKeyInfo struct {
	Set   bool   `json:"set" doc:"The core holds the ePDG pair's switchover key (it can switch the ePDG pair)"`
	KeyID string `json:"key_id,omitempty" required:"false" example:"3f9a0c51d2e4b876" doc:"The key's ID: the ePDG's GET /ha/role shows the same switchover.key_id when the key is the pair's"`
}

// ClusterEPDGView is GET /ha/cluster/epdg.
type ClusterEPDGView struct {
	ClusterEPDGSettings
	SwitchoverKey EPDGKeyInfo `json:"switchover_key" doc:"The ePDG switchover key (never the key itself)"`
}

// EPDGSwitchoverKeyInput is PUT /ha/cluster/epdg/switchover-key.
type EPDGSwitchoverKeyInput struct {
	Body struct {
		Key string `json:"key" pattern:"^[0-9a-fA-F]{64}$" doc:"The ePDG pair's switchover key, 64 hex characters, as easycore-ha switchover-key prints it on an ePDG node (never the pair key)"`
	}
}

func (s *Server) epdgView(ctx context.Context) ClusterEPDGView {
	v := ClusterEPDGView{ClusterEPDGSettings: s.epdgSettings(ctx)}
	if k, err := s.epdgKey(ctx); err == nil {
		v.SwitchoverKey = EPDGKeyInfo{Set: true, KeyID: epdgKeyID(k)}
	}
	return v
}

func (s *Server) registerClusterEPDGKey() {
	type viewOut struct{ Body ClusterEPDGView }
	huma.Register(s.api, huma.Operation{OperationID: "setHAEPDGSwitchoverKey", Method: http.MethodPut, Path: "/ha/cluster/epdg/switchover-key", Tags: []string{"high-availability"},
		Summary: "Give the core the ePDG pair's switchover key",
		Description: "The key the core signs the ePDG's POST /ha/switchover with, so the ePDG pair can be switched from any product's HA diagram. Run " +
			"`easycore-ha switchover-key` as root on either ePDG node (both derive the same key from their pair key) and paste the 64 hex characters. It is kept " +
			"in the core's secret store and never shown again: GET /ha/cluster/epdg shows its key ID, which the ePDG's role shows too when it is the pair's key. " +
			"Audited as ha.cluster.epdg_key. Needs ha.write."},
		func(ctx context.Context, in *EPDGSwitchoverKeyInput) (*viewOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			st := s.secretStore()
			if st == nil {
				return nil, problem(http.StatusServiceUnavailable, "", "no secret store")
			}
			k, _ := hex.DecodeString(in.Body.Key)
			if _, err := st.Put(ctx, epdgKeySecret, hex.EncodeToString(k), "ePDG pair switchover key (signed POST /ha/switchover)"); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "ha.cluster.epdg_key", TargetType: "ha", Details: map[string]any{"set": true, "key_id": epdgKeyID(k)}, Result: audit.ResultSuccess})
			return &viewOut{Body: s.epdgView(ctx)}, nil
		})
	huma.Register(s.api, huma.Operation{OperationID: "deleteHAEPDGSwitchoverKey", Method: http.MethodDelete, Path: "/ha/cluster/epdg/switchover-key", Tags: []string{"high-availability"},
		Summary:     "Forget the ePDG pair's switchover key",
		Description: "The core no longer signs ePDG switchovers (the ePDG pair is then switched on its nodes only). Audited as ha.cluster.epdg_key. Needs ha.write."},
		func(ctx context.Context, _ *struct{}) (*viewOut, error) {
			if _, err := require(ctx, auth.PermHAWrite); err != nil {
				return nil, err
			}
			st := s.secretStore()
			if st == nil {
				return nil, problem(http.StatusServiceUnavailable, "", "no secret store")
			}
			if err := st.Delete(ctx, epdgKeySecret); err != nil {
				return nil, s.internal(err)
			}
			s.auditWrite(ctx, audit.Entry{Action: "ha.cluster.epdg_key", TargetType: "ha", Details: map[string]any{"set": false}, Result: audit.ResultSuccess})
			return &viewOut{Body: s.epdgView(ctx)}, nil
		})
}
