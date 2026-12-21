package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/chronyconf"
)

// chronyStatus reads chronyd's live state: tracking and sources (timeState),
// sourcestats, clients (NTP and NTS-KE) and serverstats.
func (s *Server) chronyStatus(ctx context.Context) (*agentapi.ChronyStatus, error) {
	ts, err := s.timeState(ctx)
	if err != nil {
		return nil, err
	}
	st := &agentapi.ChronyStatus{Active: ts.ChronyActive, Tracking: ts.Tracking, Sources: ts.Sources,
		SourceStats: []agentapi.ChronySourceStat{}, Clients: []agentapi.ChronyClient{}, Now: time.Now().UTC()}
	if !st.Active {
		return st, nil
	}
	if out, err := run(ctx, "chronyc", "-c", "-n", "sourcestats"); err == nil {
		st.SourceStats = parseSourceStats(out)
	}
	ntp, _ := run(ctx, "chronyc", "-c", "-n", "clients")
	ke, _ := run(ctx, "chronyc", "-c", "-n", "clients", "-k")
	st.Clients = parseClients(ntp, ke)
	if out, err := run(ctx, "chronyc", "-c", "serverstats"); err == nil {
		st.ServerStats = parseServerStats(out)
	}
	return st, nil
}

func csvLines(out string) [][]string {
	var rows [][]string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			rows = append(rows, strings.Split(l, ","))
		}
	}
	return rows
}

func atof(s string) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return v }
func atou(s string) uint64  { v, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64); return v }

// parseSourceStats reads `chronyc -c -n sourcestats`: address, NP, NR,
// span, frequency, skew, offset, std dev.
func parseSourceStats(out string) []agentapi.ChronySourceStat {
	res := []agentapi.ChronySourceStat{}
	for _, f := range csvLines(out) {
		if len(f) < 8 {
			continue
		}
		res = append(res, agentapi.ChronySourceStat{Address: f[0], Samples: int(atof(f[1])), Runs: int(atof(f[2])), Span: atof(f[3]),
			Frequency: atof(f[4]), FreqSkew: atof(f[5]), Offset: atof(f[6]), StdDev: atof(f[7])})
	}
	return res
}

// parseClients reads `chronyc -c -n clients` (address, NTP packets,
// dropped, interval, interval after the rate limit, seconds since the
// last, then the command columns) and the NTS-KE columns of `clients -k`.
// chronyc writes "-" (or a huge number) for what it doesn't know.
func parseClients(ntp, ke string) []agentapi.ChronyClient {
	by := map[string]*agentapi.ChronyClient{}
	var order []string
	get := func(addr string) *agentapi.ChronyClient {
		if c, ok := by[addr]; ok {
			return c
		}
		c := &agentapi.ChronyClient{Address: addr}
		by[addr] = c
		order = append(order, addr)
		return c
	}
	for _, f := range csvLines(ntp) {
		if len(f) < 10 {
			continue
		}
		c := get(f[0])
		c.NTP, c.Dropped, c.Cmd = atou(f[1]), atou(f[2]), atou(f[6])
		if v, err := strconv.Atoi(strings.TrimSpace(f[3])); err == nil && v > -128 && v < 128 && c.NTP > 0 {
			c.Interval = &v
		}
		if v, err := strconv.ParseInt(strings.TrimSpace(f[5]), 10, 64); err == nil && v >= 0 && v < 1<<31 && c.NTP > 0 {
			c.LastNTP = &v
		}
	}
	for _, f := range csvLines(ke) {
		if len(f) < 10 {
			continue
		}
		if n := atou(f[6]); n > 0 {
			get(f[0]).NTSKE = n
		}
	}
	out := make([]agentapi.ChronyClient, 0, len(order))
	for _, a := range order {
		out = append(out, *by[a])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].NTP > out[j].NTP })
	return out
}

// parseServerStats reads `chronyc -c serverstats`.
func parseServerStats(out string) *agentapi.ChronyServerStats {
	rows := csvLines(out)
	if len(rows) == 0 || len(rows[0]) < 9 {
		return nil
	}
	f := rows[0]
	return &agentapi.ChronyServerStats{NTPReceived: atou(f[0]), NTPDropped: atou(f[1]), CmdReceived: atou(f[2]), CmdDropped: atou(f[3]),
		LogRecordsDropped: atou(f[4]), NTSKEAccepted: atou(f[5]), NTSKEDropped: atou(f[6]), AuthNTP: atou(f[7]), InterleavedNTP: atou(f[8])}
}

func (s *Server) handleChronyStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.chronyStatus(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	writeJSON(w, st)
}

// --- NTS server certificates ---

// ntsDir is where the NTS certificates live (a variable for tests).
var ntsDir = chronyconf.NTSDir

var ntsNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// chronyGroup is the group chronyd runs as after dropping root: the key
// must be readable by it and by no one else.
var chronyGroup = "_chrony"

func ntsCertInfo(name string) (agentapi.NTSCert, error) {
	c := agentapi.NTSCert{Name: name, CertPath: filepath.Join(ntsDir, name+".crt"), KeyPath: filepath.Join(ntsDir, name+".key"),
		DNSNames: []string{}, IPs: []string{}}
	cb, err := os.ReadFile(c.CertPath)
	if err != nil {
		return c, err
	}
	blk, _ := pem.Decode(cb)
	if blk == nil {
		return c, errors.New("not a PEM certificate")
	}
	leaf, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return c, err
	}
	c.Subject, c.Issuer = leaf.Subject.String(), leaf.Issuer.String()
	c.DNSNames = append(c.DNSNames, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		c.IPs = append(c.IPs, ip.String())
	}
	c.NotBefore, c.NotAfter = leaf.NotBefore.UTC(), leaf.NotAfter.UTC()
	if kb, err := os.ReadFile(c.KeyPath); err == nil {
		_, kerr := tls.X509KeyPair(cb, kb)
		c.KeyOK = kerr == nil
	}
	return c, nil
}

func ntsCerts() ([]agentapi.NTSCert, error) {
	out := []agentapi.NTSCert{}
	ents, err := os.ReadDir(ntsDir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".crt")
		if !ok || !ntsNameRe.MatchString(name) || !e.Type().IsRegular() {
			continue
		}
		if c, err := ntsCertInfo(name); err == nil {
			out = append(out, c)
		}
	}
	return out, nil
}

// ntsPairErr says in words why a certificate and key were refused
// (crypto/tls's own errors name ASN.1 internals).
func ntsPairErr(err error) error {
	m := err.Error()
	switch {
	case strings.Contains(m, "failed to find any PEM data in certificate"), strings.Contains(m, "failed to find certificate PEM data"):
		return errors.New("the certificate is not PEM: paste the -----BEGIN CERTIFICATE----- blocks")
	case strings.Contains(m, "failed to find any PEM data in key"), strings.Contains(m, "failed to find PEM block with type ending in"):
		return errors.New("the private key is not PEM: paste its -----BEGIN … PRIVATE KEY----- block")
	case strings.Contains(m, "failed to parse private key"):
		return errors.New("the private key can't be read: it must be an unencrypted PKCS #8, PKCS #1 (RSA) or SEC 1 (EC) key")
	case strings.Contains(m, "does not match"):
		return errors.New("the private key is not the certificate's: the first certificate must be the server's own, signed for this key")
	case strings.Contains(m, "unknown public key algorithm"), strings.Contains(m, "unsupported"):
		return fmt.Errorf("the key type is not supported (RSA, ECDSA or Ed25519): %v", err)
	}
	return fmt.Errorf("the certificate and key don't form a pair: %w", err)
}

// checkNTSPair validates an uploaded or issued NTS pair: PEM, a key that
// matches the first certificate, a server certificate in its validity.
func checkNTSPair(req agentapi.NTSCertRequest) error {
	if !ntsNameRe.MatchString(req.Name) {
		return badReq{errors.New("a name is 1-32 lowercase letters, digits and hyphens")}
	}
	if len(req.Cert) > 64<<10 || len(req.Key) > 16<<10 {
		return badReq{errors.New("the certificate or key is too large")}
	}
	pair, err := tls.X509KeyPair([]byte(req.Cert), []byte(req.Key))
	if err != nil {
		return badReq{ntsPairErr(err)}
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return badReq{err}
	}
	if time.Now().After(leaf.NotAfter) {
		return badReq{fmt.Errorf("the certificate expired on %s", leaf.NotAfter.Format("2006-01-02"))}
	}
	if len(leaf.DNSNames) == 0 && len(leaf.IPAddresses) == 0 {
		return badReq{errors.New("the certificate names no host (no subject alternative name): NTS clients can't check it")}
	}
	// Only PEM blocks: no text chronyd (or a reader) would trip on.
	for _, b := range []string{req.Cert, req.Key} {
		rest := []byte(b)
		for {
			var blk *pem.Block
			blk, rest = pem.Decode(rest)
			if blk == nil {
				break
			}
		}
		if strings.TrimSpace(string(rest)) != "" {
			return badReq{errors.New("only PEM blocks, please: there is other text in the certificate or key")}
		}
	}
	return nil
}

func (s *Server) ntsInstall(req agentapi.NTSCertRequest) (*agentapi.NTSCert, error) {
	if err := checkNTSPair(req); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(ntsDir, 0o755); err != nil {
		return nil, err
	}
	certPath, keyPath := filepath.Join(ntsDir, req.Name+".crt"), filepath.Join(ntsDir, req.Name+".key")
	_, err := s.writeBatch(agentapi.FileWriteBatchRequest{Files: []agentapi.FileWrite{
		{Path: certPath, Content: strings.TrimSpace(req.Cert) + "\n", Mode: 0o644, Owner: "root", Group: "root"},
		{Path: keyPath, Content: strings.TrimSpace(req.Key) + "\n", Mode: 0o640, Owner: "root", Group: chronyGroup},
	}})
	if err != nil {
		return nil, err
	}
	c, err := ntsCertInfo(req.Name)
	if err != nil {
		return nil, err
	}
	s.log.Info("NTS server certificate installed", "name", req.Name, "subject", c.Subject, "not_after", c.NotAfter)
	return &c, nil
}

// ntsInUse lists the chrony lines that name a file.
func ntsInUse(p string) []string {
	var out []string
	files, _ := filepath.Glob(filepath.Join(chronyDir, "conf.d", "*.conf"))
	files = append(files, filepath.Join(chronyDir, "chrony.conf"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for i, l := range strings.Split(string(b), "\n") {
			fl := strings.Fields(l)
			if len(fl) == 2 && (fl[0] == "ntsservercert" || fl[0] == "ntsserverkey") && fl[1] == p {
				out = append(out, fmt.Sprintf("%s:%d", f, i+1))
			}
		}
	}
	return out
}

func (s *Server) ntsRemove(name string) error {
	if !ntsNameRe.MatchString(name) {
		return badReq{errors.New("no such certificate")}
	}
	certPath, keyPath := filepath.Join(ntsDir, name+".crt"), filepath.Join(ntsDir, name+".key")
	if use := append(ntsInUse(certPath), ntsInUse(keyPath)...); len(use) > 0 {
		return badReq{fmt.Errorf("chrony still uses it (%s): remove those lines first", strings.Join(use, ", "))}
	}
	if _, err := os.Stat(certPath); err != nil {
		return badReq{errors.New("no such certificate")}
	}
	_, err := s.writeBatch(agentapi.FileWriteBatchRequest{Files: []agentapi.FileWrite{{Path: certPath, Delete: true}, {Path: keyPath, Delete: true}}})
	if err == nil {
		s.log.Info("NTS server certificate removed", "name", name)
	}
	return err
}

func (s *Server) handleNTSList(w http.ResponseWriter, r *http.Request) {
	out, err := ntsCerts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) handleNTSInstall(w http.ResponseWriter, r *http.Request) {
	var req agentapi.NTSCertRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err)
		return
	}
	c, err := s.ntsInstall(req)
	if err != nil {
		var be badReq
		if errors.As(err, &be) {
			writeErr(w, http.StatusUnprocessableEntity, "invalid", err)
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	writeJSON(w, c)
}

func (s *Server) handleNTSRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.ntsRemove(r.URL.Query().Get("name")); err != nil {
		var be badReq
		if errors.As(err, &be) {
			writeErr(w, http.StatusUnprocessableEntity, "invalid", err)
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
