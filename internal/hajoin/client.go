package hajoin

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// ErrFingerprint means the server presented another certificate than the
// one whose fingerprint the operator confirmed.
var ErrFingerprint = errors.New("the joining node's certificate does not have the confirmed fingerprint: stop, and check that the address is the right node")

// CertSummary is what a node's HTTPS certificate says, for the operator to
// compare with the joining node's page.
type CertSummary struct {
	Address     string    `json:"address"`
	Fingerprint string    `json:"fingerprint"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	NotAfter    time.Time `json:"not_after"`
}

// BaseURL makes https://host[:port] from what the operator typed (a host,
// host:port or a URL), with defPort when none is given.
func BaseURL(address, defPort string) (string, error) {
	a := strings.TrimSpace(address)
	a = strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://")
	a = strings.TrimSuffix(a, "/")
	if a == "" || strings.ContainsAny(a, "/?#@ ") {
		return "", fmt.Errorf("%q: give the joining node's management address (host or host:port)", address)
	}
	host, port, err := net.SplitHostPort(a)
	if err != nil {
		host, port = a, defPort
	}
	if host == "" {
		return "", fmt.Errorf("%q: no host", address)
	}
	if port == "" || port == "443" {
		return "https://" + bracket(host), nil
	}
	return "https://" + net.JoinHostPort(host, port), nil
}

func bracket(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

// FetchCertificate connects to base and returns the leaf certificate's
// summary, without trusting it: the operator compares the fingerprint.
func FetchCertificate(ctx context.Context, base string, timeout time.Duration) (CertSummary, error) {
	host := strings.TrimPrefix(base, "https://")
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: timeout}, Config: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}} //nolint:gosec // only to read the fingerprint, which the operator confirms
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(strings.Trim(host, "[]"), "443")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		return CertSummary{}, err
	}
	defer c.Close()
	st := c.(*tls.Conn).ConnectionState()
	if len(st.PeerCertificates) == 0 {
		return CertSummary{}, errors.New("no certificate")
	}
	leaf := st.PeerCertificates[0]
	return CertSummary{Address: base, Fingerprint: Fingerprint(leaf.Raw), Subject: leaf.Subject.CommonName, Issuer: leaf.Issuer.CommonName, NotAfter: leaf.NotAfter}, nil
}

// PinnedClient is an HTTPS client that accepts exactly one certificate:
// the leaf with fingerprint (any CA, any name).
func PinnedClient(fingerprint string, timeout time.Duration) (*http.Client, error) {
	fp, err := NormFingerprint(fingerprint)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // replaced by the pin below
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 || Fingerprint(raw[0]) != fp {
				return ErrFingerprint
			}
			return nil
		},
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: cfg, Proxy: nil, ForceAttemptHTTP2: false}}, nil
}

// Client talks to the joining node.
type Client struct {
	Base   string
	HTTP   *http.Client
	Sender *Sender
	Now    func() time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// PeerError is an error answer of the joining node.
type PeerError struct {
	Status int
	Detail string
}

func (e *PeerError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("the joining node answered %d: %s", e.Status, e.Detail)
	}
	return fmt.Sprintf("the joining node answered %d", e.Status)
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	method := http.MethodPost
	if in == nil {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if errors.Is(err, ErrFingerprint) || strings.Contains(err.Error(), ErrFingerprint.Error()) {
			return ErrFingerprint
		}
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var p struct {
			Detail string `json:"detail"`
		}
		_ = json.Unmarshal(b, &p)
		return &PeerError{Status: resp.StatusCode, Detail: p.Detail}
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil // 204: nothing to read
	}
	return json.Unmarshal(b, out)
}

// Hello greets the joining node and checks its answer.
func (c *Client) Hello(ctx context.Context, from NodeInfo) (HelloReply, error) {
	h := c.Sender.Hello(from, c.now())
	var r HelloReply
	if err := c.post(ctx, PathHello, h, &r); err != nil {
		return HelloReply{}, err
	}
	if err := c.Sender.CheckReply(h, r); err != nil {
		return HelloReply{}, fmt.Errorf("the joining node's answer: %w", err)
	}
	return r, nil
}

// SendBundle seals and sends the bundle for the server nonce of a fresh
// hello reply.
func (c *Client) SendBundle(ctx context.Context, serverNonce string, bundle []byte) (BundleReply, error) {
	m, err := c.Sender.Bundle(serverNonce, bundle, c.now())
	if err != nil {
		return BundleReply{}, err
	}
	var r BundleReply
	if err := c.post(ctx, PathBundle, m, &r); err != nil {
		return BundleReply{}, err
	}
	if err := c.Sender.CheckBundleReply(m, r); err != nil {
		return BundleReply{}, fmt.Errorf("the joining node's confirmation: %w", err)
	}
	return r, nil
}

// Retry asks the joining node to run its join again.
func (c *Client) Retry(ctx context.Context) error {
	var out struct{}
	return c.post(ctx, PathRetry, c.Sender.Retry(c.now()), &out)
}

// Progress reads the joining node's join progress (public, no secret).
func (c *Client) Progress(ctx context.Context) (Progress, error) {
	var p Progress
	err := c.post(ctx, PathProgress, nil, &p)
	return p, err
}
