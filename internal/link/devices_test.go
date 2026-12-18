package link

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/db"
)

func iphone(imsi, tac string, seen time.Time) DeviceReport {
	return DeviceReport{IMSI: imsi, Name: "iPhone · iOS 27.3", ModelName: "iPhone", Vendor: "Apple", Model: "iPhone", OS: "iOS 27.3",
		TAC: tac, Recognised: true, Registered: true, LastSeen: seen}
}

func TestCleanDevices(t *testing.T) {
	long := strings.Repeat("x", 400)
	got := CleanDevices([]DeviceReport{
		{IMSI: "001010000000001", Name: "A", TAC: "123"},
		{IMSI: "bad", Name: "B"},
		{IMSI: "001010000000002", Name: ""},
		{IMSI: "001010000000003", Name: long, TAC: "35027005"},
	})
	if len(got) != 2 || got[0].TAC != "" || len([]rune(got[1].Name)) != 255 || got[1].TAC != "35027005" {
		t.Errorf("%+v", got)
	}
}

func TestDeviceStoresKeepNewestAndLearnTAC(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for name, st := range map[string]DeviceStore{"mem": &MemDeviceStore{}, "sql": sqlStore(t)} {
		t.Run(name, func(t *testing.T) {
			if r, err := st.PutDevices(ctx, "ims.example.net", []DeviceReport{
				iphone("001010000000001", "35027005", t0),
				{IMSI: "001010000000002", Name: "SomethingElse/1.0", LastSeen: t0, TAC: "35999999"},
			}, t0); err != nil || r.Stored != 2 || r.TACs != 1 {
				t.Fatalf("%+v %v", r, err)
			}
			// An older report does not replace; a report without a TAC keeps it.
			old := iphone("001010000000001", "", t0.Add(-time.Hour))
			old.Name = "Old"
			newer := DeviceReport{IMSI: "001010000000002", Name: "Samsung Galaxy S22 (SM-S901U1)", LastSeen: t0.Add(time.Minute)}
			if _, err := st.PutDevices(ctx, "ims.example.net", []DeviceReport{old, newer}, t0.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			devs, tacs, err := st.Devices(ctx)
			if err != nil || len(devs) != 2 || len(tacs) != 1 {
				t.Fatalf("%+v %+v %v", devs, tacs, err)
			}
			by := map[string]Device{}
			for _, d := range devs {
				by[d.IMSI] = d
			}
			if d := by["001010000000001"]; d.Name != "iPhone · iOS 27.3" || d.TAC != "35027005" {
				t.Errorf("older report replaced: %+v", d)
			}
			if d := by["001010000000002"]; d.Name != "Samsung Galaxy S22 (SM-S901U1)" || d.TAC != "35999999" {
				t.Errorf("newer report / kept TAC: %+v", d)
			}
			if tacs[0].TAC != "35027005" || tacs[0].Name != "iPhone" || tacs[0].Source != "ims.example.net" {
				t.Errorf("%+v", tacs[0])
			}
		})
	}
}

func sqlStore(t *testing.T) DeviceStore {
	spec := os.Getenv("EASYOPEN5GS_TEST_DB")
	if spec == "" {
		t.Skip("EASYOPEN5GS_TEST_DB not set (user:password@host:port/database)")
	}
	cred, rest, _ := strings.Cut(spec, "@")
	user, pass, _ := strings.Cut(cred, ":")
	addr, name, _ := strings.Cut(rest, "/")
	ctx := context.Background()
	d, err := db.Open(ctx, appconfig.Database{User: user, Password: pass, Address: addr, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM ims_device_tacs", "DELETE FROM ims_devices"} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return SQLDeviceStore{DB: d}
}

func TestDevicesViewStates(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	r.svc.d.Devices = &MemDeviceStore{}
	v, err := r.svc.DevicesView(ctx)
	if err != nil || v.Source.Link != "none" || !v.Source.Stale || len(v.Devices) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	r.pair(t, "198.51.100.30", nil)
	l := r.link(t)
	if _, err := r.svc.PutDevices(ctx, l, DevicesRequest{Devices: []DeviceReport{iphone("001010000000001", "35027005", r.now)}}); err != nil {
		t.Fatal(err)
	}
	hb := r.now
	l.LastHeartbeatAt = &hb
	_ = r.store.SaveLink(ctx, l)
	if v, _ = r.svc.DevicesView(ctx); v.Source.Link != "linked" || v.Source.Stale || len(v.Devices) != 1 {
		t.Errorf("linked: %+v", v.Source)
	}
	r.now = r.now.Add(10 * time.Minute)
	if v, _ = r.svc.DevicesView(ctx); v.Source.Link != "unreachable" || !v.Source.Stale {
		t.Errorf("unreachable: %+v", v.Source)
	}
	l = r.link(t)
	l.State = StateUnlinked
	_ = r.store.SaveLink(ctx, l)
	if v, _ = r.svc.DevicesView(ctx); v.Source.Link != "unlinked" || !v.Source.Stale || len(v.Devices) != 1 || v.Source.Name != "ims.example.net" {
		t.Errorf("unlinked keeps the names: %+v %+v", v.Source, v.Devices)
	}
	too := make([]DeviceReport, MaxDevicesPerCall+1)
	if _, err := r.svc.PutDevices(ctx, l, DevicesRequest{Devices: too}); err == nil {
		t.Error("over the limit accepted")
	}
}

// A recognised phone whose REGISTER sent no IMEI takes the TAC of the IMEISV
// the core stored for its IMSI, so that TAC is named too.
func TestPutDevicesLearnsTACFromStoredIMEISV(t *testing.T) {
	ctx := context.Background()
	r := newRig(t)
	r.svc.d.Devices = &MemDeviceStore{}
	r.subs.imeisv = map[string]string{"001010000000002": "3502700512345601"}
	r.pair(t, "198.51.100.30", nil)
	rep := iphone("001010000000002", "", r.now)
	if _, err := r.svc.PutDevices(ctx, r.link(t), DevicesRequest{Devices: []DeviceReport{rep}}); err != nil {
		t.Fatal(err)
	}
	v, _ := r.svc.DevicesView(ctx)
	if len(v.TACs) != 1 || v.TACs[0].TAC != "35027005" || v.TACs[0].Name != "iPhone" || v.Devices[0].TAC != "35027005" {
		t.Errorf("%+v %+v", v.TACs, v.Devices)
	}
}
