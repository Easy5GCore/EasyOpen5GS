package iperflog

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/db"
	"github.com/Easy5GCore/EasyOpen5GS/internal/speedlog"
)

// The SQL store against a real MariaDB (EASYOPEN5GS_TEST_DB=user:pass@host:port/name),
// the same way the speed-test log is checked; skipped without it.
func TestSQLStoreRoundTrip(t *testing.T) {
	spec := os.Getenv("EASYOPEN5GS_TEST_DB")
	if spec == "" {
		t.Skip("EASYOPEN5GS_TEST_DB is not set")
	}
	cred, rest, _ := strings.Cut(spec, "@")
	user, pass, _ := strings.Cut(cred, ":")
	addr, name, _ := strings.Cut(rest, "/")
	ctx := context.Background()
	d, err := db.Open(ctx, appconfig.Database{User: user, Password: pass, Address: addr, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM iperf_results", "DELETE FROM app_settings WHERE name = 'iperf.results'"} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	st := SQLStore{DB: d}
	rep := report(t, "tcp_download.jsonl")
	in := Result{Test: rep.Test, Raw: rep.Raw, RATStart: "4g", RATEnd: "5g",
		UE:        speedlog.UE{Known: true, IMSI: "001010000000001", MSISDN: []string{"15555550101", "15555550102"}, DeviceName: "Test phone", DNN: "internet", RAT: "5g", CellID: 7},
		UserPlane: speedlog.UserPlane{UPF: speedlog.Plane{Backend: "native", Workers: 4}, SGWU: speedlog.Plane{Backend: "socket"}, CoreVersion: "2.7.5", Key: "UPF native w4"}}
	id, err := st.Insert(ctx, in)
	if err != nil || id == 0 {
		t.Fatalf("insert %d %v", id, err)
	}
	got, err := st.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.RATStart != "4g" || got.RATEnd != "5g" || got.Raw != rep.Raw || got.Direction != DirDownload || got.UpBps != nil || got.DownBps == nil || *got.DownBps != *rep.DownBps {
		t.Errorf("round trip %+v", got.Test)
	}
	if got.RTTMeanUs == nil || *got.RTTMeanUs != 89 || got.Retransmits == nil || len(got.Intervals) != len(rep.Intervals) || got.Intervals[0].RTTUs == nil {
		t.Errorf("tcp stats %v %v %d", got.RTTMeanUs, got.Retransmits, len(got.Intervals))
	}
	if !got.UE.Known || got.UE.CellID != 7 || len(got.UE.MSISDN) != 2 || got.UserPlane.UPF.Workers != 4 || got.UserPlane.Key != "UPF native w4" || !got.Time.Equal(rep.Time) {
		t.Errorf("ue/setup %+v %+v %v", got.UE, got.UserPlane, got.Time)
	}
	for _, f := range []Filter{{RAT: "4g"}, {RAT: "5g"}, {Protocol: "tcp", Direction: DirDownload, Status: StatusOK}, {IMSI: "00101"}, {MSISDN: "0102"}, {Setup: "UPF native w4"}, {DNN: "internet"}} {
		if l, n, err := st.List(ctx, f, 0, 10); err != nil || n != 1 || len(l) != 1 || l[0].Raw != "" {
			t.Errorf("filter %+v: %d %v", f, n, err)
		}
	}
	for _, f := range []Filter{{RAT: "wifi"}, {Protocol: "udp"}, {Status: StatusFailed}, {From: time.Now().Add(time.Hour)}} {
		if _, n, _ := st.List(ctx, f, 0, 10); n != 0 {
			t.Errorf("filter %+v matched", f)
		}
	}
	if err := st.SetSettings(ctx, Settings{MaxResults: 5, MaxAgeDays: 9}); err != nil {
		t.Fatal(err)
	}
	if s, _ := st.Settings(ctx); s.MaxResults != 5 || s.MaxAgeDays != 9 {
		t.Errorf("settings %+v", s)
	}
	for i := 0; i < 3; i++ {
		in.Time = in.Time.Add(time.Minute)
		_, _ = st.Insert(ctx, in)
	}
	if n, err := st.Prune(ctx, time.Time{}, 2); err != nil || n != 2 {
		t.Errorf("prune %d %v", n, err)
	}
	if n, _ := st.Delete(ctx, []uint64{id, 99999}); n > 1 {
		t.Errorf("delete %d", n)
	}
}
