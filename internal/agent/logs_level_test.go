package agent

import (
	"strconv"
	"strings"
	"testing"
)

func TestLevelFromText(t *testing.T) {
	for msg, want := range map[string]int{
		"12/17 04:36:00.123: [amf] DEBUG: ngap_handle() (../src/amf/ngap-handler.c:337)": 7,
		"12/17 04:36:00.123: [mme] ERROR: No S1 association (../src/mme/s1ap-path.c:99)": 3,
		"12/17 04:36:00.123: [app] WARNING: unknown key `x` (../lib/app/ogs-config.c:1)": 4,
		"12/17 04:36:00.123: [smf] INFO: [Added] Number of SMF-UEs is now 1":             6,
		"12/17 04:36:00.123: [upf] FATAL: pfcp_server() failed":                          2,
		"[12/10/2026 22:16:28] [ERROR] Deleted 127.0.0.1-36384 from hss":                 3,
	} {
		if got, ok := levelFromText(msg); !ok || got != want {
			t.Errorf("%q: got %d %v, want %d", msg, got, ok, want)
		}
	}
	if _, ok := levelFromText("plain line ERROR: not at start"); ok {
		t.Error("matched a level marker mid-line")
	}
	// ANSI colour codes, then "12/17 04:36:00.123: [amf] ERROR: x".
	msg := "\x1b[0;39;49m12/17 04:36:00.123: [amf] ERROR: x"
	var codes []string
	for _, b := range []byte(msg) {
		codes = append(codes, strconv.Itoa(int(b)))
	}
	j := &logJSON{Message: []byte("[" + strings.Join(codes, ",") + "]"), Transport: "stdout", Priority: "6", Unit: "open5gs-amfd.service"}
	e, ok := toEntry(j, false)
	if !ok || e.Message != "12/17 04:36:00.123: [amf] ERROR: x" || e.Priority != 3 {
		t.Errorf("toEntry: %+v", e)
	}
	// systemd-coredump's crash record belongs to the unit that crashed.
	j = &logJSON{Message: []byte(`"Process 4242 (open5gs-smfd) of user 104 dumped core."`), Transport: "journal", Priority: "2",
		Unit: "systemd-coredump@0-2519-651960_649211-0.service", CoredumpUnit: "open5gs-smfd.service"}
	if e, ok := toEntry(j, false); !ok || e.Unit != "open5gs-smfd.service" {
		t.Errorf("crash record: %+v", e)
	}
}

func TestLevelFromStructuredLines(t *testing.T) {
	for msg, want := range map[string]int{
		`{"time":"2026-12-17T12:13:44.1Z","level":"WARN","msg":"http","method":"GET","status":200}`: 4,
		`{"time":"2026-12-17T12:13:44.1Z","level":"INFO","msg":"starting"}`:                         6,
		`{"time":"2026-12-17T12:13:44.1Z","level":"ERROR","msg":"x"}`:                               3,
		`{"time":"2026-12-17T12:13:44.1Z","level":"DEBUG-4","msg":"x"}`:                             7,
		`{"level":"debug","caller":"transportlayer","message":"getting connection"}`:                7,
		`logger=settings t=2026-12-17T12:13:42.19Z level=info msg="Starting Grafana"`:               6,
		`logger=ngalert t=2026-12-17T12:13:42.19Z level=warn msg="x"`:                               4,
		`lvl=eror msg="query failed"`:                                                               3,
		`time=2026-12-17T12:13:42.190Z level=ERROR source=main.go:1 msg="x"`:                        3,
	} {
		if got, ok := levelFromText(msg); !ok || got != want {
			t.Errorf("%q: got %d %v, want %d", msg, got, ok, want)
		}
	}
	for _, msg := range []string{
		`{"time":"2026-12-17T12:13:44.1Z","msg":"no level"}`,
		`{"level":3,"msg":"numeric level"}`,
		`{not json "level":"ERROR"}`,
		`plain text with level=error inside`,
		`Warning: unable to create schema link`,
	} {
		if p, ok := levelFromText(msg); ok {
			t.Errorf("%q: got level %d, want none", msg, p)
		}
	}
	j := &logJSON{Message: []byte(`"{\"time\":\"2026-12-17T12:13:44Z\",\"level\":\"WARN\",\"msg\":\"http\"}"`), Transport: "stdout", Priority: "6",
		Unit: "easyopen5gs-api.service"}
	if e, ok := toEntry(j, false); !ok || e.Priority != 4 {
		t.Errorf("slog WARN line: %+v", e)
	}
}

func TestRedactKeepsPrefixCallID(t *testing.T) {
	in := `1(25113) ERROR: {1 1 REGISTER 9b13ed2d712342858b2dc27e91b4249b@easyopen5gs-test REGISTER} ims_qos: x`
	if got := RedactLogLine(in); got != in {
		t.Errorf("Call-ID in the log prefix was masked: %q", got)
	}
	key := `K is 465b5ce8b199b49faa5f0a2ee238a6bc here`
	if got := RedactLogLine(key); got == key {
		t.Error("a bare 32-hex key was not masked")
	}
}
