package speedtest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts
}

func TestStaticClient(t *testing.T) {
	ts := newTestServer(t)
	for _, p := range []string{"/", "/speedtest.js", "/speedtest_worker.js", "/LICENSE.librespeed-LGPL-3.0"} {
		r, err := http.Get(ts.URL + p)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, r)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if len(b) < 1000 {
			t.Errorf("%s: only %d bytes", p, len(b))
		}
	}
	// The page asks the endpoints at the client's default paths, and does
	// not switch telemetry on.
	w, _ := http.Get(ts.URL + "/speedtest_worker.js")
	b, _ := io.ReadAll(w.Body)
	for _, want := range []string{`url_dl: "backend/garbage.php"`, `url_ul: "backend/empty.php"`, `url_getIp: "backend/getIP.php"`, "telemetry_level: 0"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("client no longer contains %q: the endpoints may have moved", want)
		}
	}
	idx, _ := http.Get(ts.URL + "/")
	ib, _ := io.ReadAll(idx.Body)
	if bytes.Contains(ib, []byte("telemetry_level")) {
		t.Error("the page must not enable telemetry")
	}
}

func TestEndpointNames(t *testing.T) {
	for p, want := range map[string]string{
		"/backend/empty.php": "empty", "/backend/garbage.php": "garbage", "/backend/getIP.php": "getip",
		"/empty": "empty", "/garbage": "garbage", "/getip": "getip", "/": "", "/speedtest.js": "",
	} {
		if got := endpoint(p); got != want {
			t.Errorf("endpoint(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestDownload(t *testing.T) {
	ts := newTestServer(t)
	r, err := http.Get(ts.URL + "/backend/garbage.php?ckSize=6&r=0.5")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	n, _ := io.Copy(io.Discard, r.Body)
	if n != 6<<20 || r.ContentLength != 6<<20 {
		t.Errorf("got %d bytes, content-length %d, want %d", n, r.ContentLength, 6<<20)
	}
	if !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		t.Error("a download must not be cacheable")
	}
}

func TestChunkMiB(t *testing.T) {
	for in, want := range map[string]int{"": 4, "x": 4, "0": 4, "-3": 4, "7": 7, "1024": 1024, "99999": 1024} {
		if got := ChunkMiB(in); got != want {
			t.Errorf("ChunkMiB(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestUploadSinkAndPing(t *testing.T) {
	ts := newTestServer(t)
	body := bytes.NewReader(make([]byte, 5<<20))
	r, err := http.Post(ts.URL+"/backend/empty.php?r=1", "application/octet-stream", body)
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("upload: %v %v", err, r)
	}
	if b, _ := io.ReadAll(r.Body); len(b) != 0 {
		t.Errorf("the sink answered %d bytes", len(b))
	}
	r.Body.Close()
	r, err = http.Get(ts.URL + "/backend/empty.php")
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("ping: %v %v", err, r)
	}
	r.Body.Close()
}

func TestGetIP(t *testing.T) {
	s, _ := New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/backend/getIP.php?isp=true", nil)
	req.RemoteAddr = "10.45.0.7:51234"
	s.ServeHTTP(rec, req)
	if rec.Body.String() != "10.45.0.7" {
		t.Errorf("getIP = %q", rec.Body.String())
	}
}

func TestServeFreebind(t *testing.T) {
	// 192.0.2.77 (TEST-NET-1) is not on this host: IP_FREEBIND lets the
	// listener bind it anyway, as the gateways may not exist at start.
	s, _ := New()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	ln, err := Listen(ctx, "192.0.2.77:0")
	if err != nil {
		t.Skipf("freebind unavailable here: %v", err)
	}
	ln.Close()
	go func() { done <- Serve(ctx, s, []string{"127.0.0.1:0"}) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop")
	}
	if err := Serve(context.Background(), s, nil); err == nil {
		t.Error("no address must be an error")
	}
}
