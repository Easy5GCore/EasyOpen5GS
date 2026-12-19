package speedlog

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The start access is stored next to the end access; they differ when the
// phone changed access during the test.
func TestRATStartAndEndStored(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		svc, _ := newSvc(st) // 192.0.2.5 resolves to 5g now
		ctx := context.Background()
		r := rep("192.0.2.5")
		r.RATStart = "4g"
		res, err := svc.Ingest(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		got, err := st.Get(ctx, res.ID)
		if err != nil || got.RATStart != "4g" || got.UE.RAT != "5g" || !got.Mixed() {
			t.Fatalf("stored %+v %v", got, err)
		}
		r = rep("192.0.2.5")
		r.RATStart = "bogus <script>"
		res, _ = svc.Ingest(ctx, r)
		if got, _ := st.Get(ctx, res.ID); got.RATStart != "" || got.Mixed() {
			t.Errorf("an unknown start access is dropped: %+v", got)
		}
	})
}

func TestRATFilterAndSummary(t *testing.T) {
	each(t, func(t *testing.T, st Store) {
		svc, now := newSvc(st)
		ctx := context.Background()
		add := func(start string) {
			*now = now.Add(time.Minute)
			r := rep("192.0.2.5")
			r.RATStart = start
			if _, err := svc.Ingest(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		add("5g")
		add("4g") // 4G -> 5G
		add("")
		count := func(rat string) int {
			_, n, err := st.List(ctx, Filter{RAT: rat}, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if count("5g") != 3 || count("4g") != 1 || count("mixed") != 1 || count("wifi") != 0 {
			t.Errorf("filters: 5g %d 4g %d mixed %d", count("5g"), count("4g"), count("mixed"))
		}
		rs, _, _ := st.List(ctx, Filter{}, 0, 0)
		s := Summarize(rs)
		by := map[string]Group{}
		for _, g := range s.ByRAT {
			by[g.Key] = g
		}
		if by["5g"].Tests != 2 || by["5g"].Label != "5G (NR)" || by["4g>5g"].Tests != 1 || by["4g>5g"].Mixed != 1 ||
			!strings.Contains(by["4g>5g"].Label, "4G → 5G") || s.Total.Mixed != 1 {
			t.Errorf("by rat %+v total %+v", s.ByRAT, s.Total)
		}
		// One IMSI, one row per access.
		if len(s.ByUE) != 2 || s.ByUE[0].Key != s.ByUE[1].Key || s.ByUE[0].RAT == s.ByUE[1].RAT {
			t.Errorf("by ue %+v", s.ByUE)
		}
		var buf bytes.Buffer
		if err := WriteCSV(&buf, rs); err != nil {
			t.Fatal(err)
		}
		rows, _ := csv.NewReader(&buf).ReadAll()
		col := map[string]int{}
		for i, h := range rows[0] {
			col[h] = i
		}
		changed := 0
		for _, r := range rows[1:] {
			if r[col["rat_changed"]] == "yes" && r[col["rat_start"]] == "4g" && r[col["rat_end"]] == "5g" {
				changed++
			}
		}
		if changed != 1 {
			t.Errorf("csv rows %v", rows)
		}
	})
}

func TestWhois(t *testing.T) {
	st := &MemStore{}
	svc, now := newSvc(st)
	ctx := context.Background()
	w, err := svc.Whois(ctx, "192.0.2.5")
	if err != nil || !w.Known || w.RAT != "5g" || w.Label != "5G (NR)" || w.CellID != 4660 || w.RadioName != "gnb-1" {
		t.Fatalf("whois %+v %v", w, err)
	}
	// Everything else the core knows is carried; the subscriber never is.
	if w.RadioID != 123456 || w.RadioAddr != "198.51.100.7" || w.RadioGTP != "198.51.100.8" || w.TAC != 7 || w.PLMN != "00101" ||
		w.DNN != "internet" || w.SST != 1 || w.SD != "000001" || w.QoS != 9 || w.AMBRUL != 1e9 || w.AMBRDL != 2e9 || !w.Connected {
		t.Errorf("whois detail %+v", w)
	}
	if b, _ := json.Marshal(w); strings.Contains(string(b), "0010100") || strings.Contains(string(b), "15555550101") {
		t.Errorf("whois leaked identity: %s", b)
	}
	if w, err = svc.Whois(ctx, "192.0.2.77"); err != nil || w.Known {
		t.Errorf("pool address without a session: %+v %v", w, err)
	}
	if _, err = svc.Whois(ctx, "203.0.113.4"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("outside the pools: %v", err)
	}
	if _, err = svc.Whois(ctx, "not-an-ip"); !errors.Is(err, ErrInvalid) {
		t.Errorf("invalid: %v", err)
	}
	for i := 0; i < whoisBurst; i++ {
		_, err = svc.Whois(ctx, "192.0.2.5")
	}
	if !errors.Is(err, ErrRateLimited) {
		t.Errorf("rate: %v", err)
	}
	*now = now.Add(time.Minute)
	if _, err = svc.Whois(ctx, "192.0.2.5"); err != nil {
		t.Errorf("after the refill: %v", err)
	}
}

func TestWhoisOverTheSocketHasNoIdentity(t *testing.T) {
	st := &MemStore{}
	svc, _ := newSvc(st)
	// The handler's raw answer: access and cell only.
	rec := httptest.NewRecorder()
	IngestHandler(svc).ServeHTTP(rec, httptest.NewRequest("GET", "/whois?ip=192.0.2.5", nil))
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, "0010100") || strings.Contains(body, "15555550101") || strings.Contains(body, "Pixel") {
		t.Errorf("whois leaked identity or failed: %d %s", rec.Code, body)
	}
	for ip, code := range map[string]int{"203.0.113.4": http.StatusForbidden, "x": http.StatusBadRequest, "": http.StatusBadRequest} {
		rec = httptest.NewRecorder()
		IngestHandler(svc).ServeHTTP(rec, httptest.NewRequest("GET", "/whois?ip="+ip, nil))
		if rec.Code != code {
			t.Errorf("ip %q: %d, want %d", ip, rec.Code, code)
		}
	}
	// The client over a real socket.
	sock := filepath.Join(t.TempDir(), "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeIngest(ctx, sock, svc) }()
	t.Cleanup(func() { cancel(); <-done })
	var w Whois
	var err error
	for i := 0; i < 100; i++ {
		if w, err = Lookup(ctx, sock, "192.0.2.5"); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || w.RAT != "5g" {
		t.Fatalf("lookup %+v %v", w, err)
	}
	if _, err = Lookup(ctx, sock, "203.0.113.4"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("refused: %v", err)
	}
}
