package speedtest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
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
	// The page asks the endpoints at the client's default paths; the client
	// stays telemetry-off by default and the page turns it on for backend/results.
	w, _ := http.Get(ts.URL + "/speedtest_worker.js")
	b, _ := io.ReadAll(w.Body)
	for _, want := range []string{`url_dl: "backend/garbage.php"`, `url_ul: "backend/empty.php"`, `url_getIp: "backend/getIP.php"`, "telemetry_level: 0"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("client no longer contains %q: the endpoints may have moved", want)
		}
	}
	idx, _ := http.Get(ts.URL + "/")
	ib, _ := io.ReadAll(idx.Body)
	for _, want := range []string{`s.setParameter("telemetry_level","full")`, `s.setParameter("url_telemetry","backend/results")`} {
		if !bytes.Contains(ib, []byte(want)) {
			t.Errorf("the page no longer contains %q: results would not be kept", want)
		}
	}
}

func TestEndpointNames(t *testing.T) {
	for p, want := range map[string]string{
		"/backend/empty.php": "empty", "/backend/garbage.php": "garbage", "/backend/getIP.php": "getip",
		"/empty": "empty", "/garbage": "garbage", "/getip": "getip", "/backend/results": "results", "/results": "results", "/results/telemetry.php": "results", "/": "", "/speedtest.js": "",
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

func postResults(t *testing.T, url string, fields map[string]string, multi bool) *http.Response {
	t.Helper()
	var body bytes.Buffer
	ct := "application/x-www-form-urlencoded"
	if multi {
		mw := multipart.NewWriter(&body)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		_ = mw.Close()
		ct = mw.FormDataContentType()
	} else {
		q := neturl.Values{}
		for k, v := range fields {
			q.Set(k, v)
		}
		body.WriteString(q.Encode())
	}
	req, _ := http.NewRequest(http.MethodPost, url, &body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("User-Agent", "TestPhone/1.0")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Body.Close() })
	return r
}

// The page's telemetry post (LibreSpeed's form) is forwarded with what only
// the server knows; the page's own claim of its address is ignored.
func TestResultsAreForwarded(t *testing.T) {
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var got []speedlog.Report
	s.Report = func(_ context.Context, r speedlog.Report) (uint64, error) {
		got = append(got, r)
		return uint64(len(got)), nil
	}
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	fields := map[string]string{"dl": "95.10", "ul": "20.50", "ping": "31.2", "jitter": "4.1", "log": "1: dlTest: 95.10, took 100ms\n",
		"ispinfo": `{"processedString":"203.0.113.50 - spoofed"}`, "extra": "{}"}
	for _, multi := range []bool{true, false} {
		r := postResults(t, ts.URL+"/backend/results", fields, multi)
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 || !strings.HasPrefix(string(b), "id ") {
			t.Fatalf("multipart=%v: %d %q", multi, r.StatusCode, b)
		}
	}
	if len(got) != 2 {
		t.Fatalf("forwarded %d", len(got))
	}
	g := got[0]
	if g.ClientIP != "127.0.0.1" || g.UserAgent != "TestPhone/1.0" || g.Down != "95.10" || g.Up != "20.50" || g.Ping != "31.2" ||
		g.Jitter != "4.1" || !strings.Contains(g.Log, "dlTest") || !strings.HasPrefix(g.ServerAddr, "127.0.0.1:") {
		t.Errorf("report %+v", g)
	}
}

func TestResultsErrors(t *testing.T) {
	s, _ := New()
	next := error(nil)
	s.Report = func(context.Context, speedlog.Report) (uint64, error) { return 5, next }
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	if r, _ := http.Get(ts.URL + "/backend/results"); r.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", r.StatusCode)
	}
	for err, want := range map[error]int{speedlog.ErrInvalid: 422, speedlog.ErrNotAllowed: 403, speedlog.ErrRateLimited: 429, errors.New("socket down"): 502} {
		next = err
		if r := postResults(t, ts.URL+"/backend/results", map[string]string{"dl": "1"}, true); r.StatusCode != want {
			t.Errorf("%v: %d, want %d", err, r.StatusCode, want)
		}
	}
	// An oversized post is refused before it is read in full.
	big := map[string]string{"log": strings.Repeat("x", 200<<10)}
	next = nil
	if r := postResults(t, ts.URL+"/backend/results", big, true); r.StatusCode != http.StatusBadRequest {
		t.Errorf("oversized: %d", r.StatusCode)
	}
	// With no sink (results not kept) the page is told so.
	s.Report = nil
	if r := postResults(t, ts.URL+"/backend/results", map[string]string{"dl": "1"}, true); r.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("no sink: %d", r.StatusCode)
	}
}

func TestPageParams(t *testing.T) {
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetParams([]string{"time_dl_max=20", "overheadCompensationFactor=1.1", "xhr_dlMultistream=4"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	for _, p := range []string{"/", "/index.html"} {
		r, err := http.Get(ts.URL + p)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, r)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		for _, want := range []string{`s.setParameter("time_dl_max",20);`, `s.setParameter("overheadCompensationFactor",1.1);`, `s.setParameter("xhr_dlMultistream",4);`, `"telemetry_level","full"`} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s lacks %s", p, want)
			}
		}
		if strings.Contains(string(b), paramMarker) {
			t.Errorf("%s keeps the marker", p)
		}
	}
}

// Free text never reaches the page, and turning the log off both stops the
// page posting and makes the endpoint refuse a post from a stale page.
func TestPageParamsRefusedAndLogOff(t *testing.T) {
	s, _ := New()
	for _, bad := range []string{"nope=1", "time_dl_max=1);alert(1", "time_dl_max", "overheadCompensationFactor=x", "xhr_dlMultistream=1.5"} {
		if err := s.SetParams([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	s, _ = New()
	s.Report = func(context.Context, speedlog.Report) (uint64, error) {
		t.Error("result forwarded while the log is off")
		return 1, nil
	}
	if err := s.SetParams([]string{"telemetry_level=0"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	r, _ := http.Get(ts.URL + "/")
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(b), `s.setParameter("telemetry_level",0);`) || strings.Contains(string(b), `"telemetry_level","full"`) {
		t.Errorf("page still logs:\n%s", b)
	}
	resp, err := http.Post(ts.URL+"/backend/results", "application/x-www-form-urlencoded", strings.NewReader("dl=1"))
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("results with the log off: %v %v", err, resp)
	}
}

// The page shows the access next to the address, asked from backend/rat.
func TestPageShowsRAT(t *testing.T) {
	ts := newTestServer(t)
	r, _ := http.Get(ts.URL + "/")
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	for _, want := range []string{`id="rat"`, `backend/rat`, `id="connBody"`, `Your connection`, `radio_address`, `radio_id`, `cell_id`, `tac`, `plmn`, `sst`, `qos`, `ambr_dl`,
		`eo5gs-theme`, `data-theme="dark"`, `backdrop-filter`, `LICENSE.librespeed-LGPL-3.0`, `//EASYOPEN5GS_PARAMS`, `id="startStopBtn"`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("the page lost %q: the access would not be shown", want)
		}
	}
	// Nothing is fetched from outside, and the page writes network-supplied text with textContent only.
	for _, bad := range []string{"http://", "https://", "innerhtml", "@import", "fonts.googleapis"} {
		if bytes.Contains(bytes.ToLower(b), []byte(bad)) {
			t.Errorf("the page contains %q", bad)
		}
	}
	for _, bad := range []string{"imsi", "msisdn"} {
		if bytes.Contains(bytes.ToLower(b), []byte(bad)) {
			t.Errorf("the page mentions %q", bad)
		}
	}
}

func TestRATLookupAtStartAndEnd(t *testing.T) {
	s, _ := New()
	calls := 0
	s.Whois = func(_ context.Context, ip string) (speedlog.Whois, error) {
		calls++
		if ip != "10.45.0.7" {
			return speedlog.Whois{}, speedlog.ErrNotAllowed
		}
		return speedlog.Whois{Known: true, RAT: "4g", Label: "4G (LTE)", CellID: 12800, RadioName: "enb-1",
			RadioID: 50, RadioAddr: "198.51.100.7", TAC: 1, PLMN: "00101", DNN: "internet", QoS: 9, AMBRUL: 1e9, AMBRDL: 2e9}, nil
	}
	var rep speedlog.Report
	s.Report = func(_ context.Context, r speedlog.Report) (uint64, error) { rep = r; return 3, nil }
	do := func(method, path string, body io.Reader, ct string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, body)
		req.RemoteAddr = "10.45.0.7:4000"
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		s.ServeHTTP(rec, req)
		return rec
	}
	do("GET", "/backend/getIP.php", nil, "")
	rec := do("GET", "/backend/rat?r=1", nil, "")
	body := rec.Body.String()
	if calls != 1 || !strings.Contains(body, `"label":"4G (LTE)"`) || !strings.Contains(body, `"cell_id":12800`) ||
		!strings.Contains(body, `"radio_address":"198.51.100.7"`) || !strings.Contains(body, `"radio_id":50`) || !strings.Contains(body, `"tac":1`) ||
		!strings.Contains(body, `"dnn":"internet"`) || !strings.Contains(body, `"qos":9`) || !strings.Contains(body, `"ambr_dl":2000000000`) ||
		!strings.Contains(body, `"ip":"10.45.0.7"`) ||
		strings.Contains(strings.ToLower(body), "imsi") {
		t.Errorf("rat = %q after %d lookups (the start lookup is reused)", body, calls)
	}
	form := neturl.Values{"dl": {"10"}, "ping": {"5"}}
	do("POST", "/backend/results", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if rep.RATStart != "4g" {
		t.Errorf("the report carries start access %q", rep.RATStart)
	}
	// A failed lookup: the page still gets its address and an empty answer.
	req := httptest.NewRequest("GET", "/backend/getIP.php", nil)
	req.RemoteAddr = "172.30.0.9:1"
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Body.String() != "172.30.0.9" {
		t.Errorf("getIP = %q", rec.Body.String())
	}
	req = httptest.NewRequest("GET", "/backend/rat", nil)
	req.RemoteAddr = "172.30.0.9:1"
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), `"known":true`) || !strings.Contains(rec.Body.String(), `"ip":"172.30.0.9"`) || strings.Contains(rec.Body.String(), "radio_address") {
		t.Errorf("rat after a failed lookup = %q", rec.Body.String())
	}
}
