package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
	"github.com/Easy5GCore/EasyOpen5GS/internal/backupfmt"
)

// fakeDB keeps each database as one string; the app_settings of the
// easyopen5gs database are a map inside it.
type fakeDB struct {
	mu       sync.Mutex
	dbs      map[string]string
	settings map[string]string
	queries  []string
}

func (f *fakeDB) Databases(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for d := range f.dbs {
		out = append(out, d)
	}
	return append(out, "mysql"), nil
}

func (f *fakeDB) Size(context.Context, string) (int64, error) { return 1000, nil }

func (f *fakeDB) Dump(_ context.Context, db string, schemaOnly []string, w io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	content := f.dbs[db]
	if db == "easyopen5gs" {
		content += "|network.model=" + f.settings["network.model"]
	}
	_, err := fmt.Fprintf(w, "DB %s\n%s\nSCHEMA-ONLY %s\n", db, content, strings.Join(schemaOnly, ","))
	return err
}

func (f *fakeDB) Load(_ context.Context, r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	lines := strings.SplitN(string(b), "\n", 3)
	db := strings.TrimPrefix(lines[0], "DB ")
	f.mu.Lock()
	defer f.mu.Unlock()
	content := lines[1]
	if db == "easyopen5gs" {
		c, model, _ := strings.Cut(content, "|network.model=")
		content = c
		f.settings["network.model"] = model
	}
	f.dbs[db] = content
	return nil
}

var settingRe = regexp.MustCompile(`WHERE name = '([a-z.]+)'`)

func (f *fakeDB) Query(_ context.Context, sql string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, sql)
	switch {
	case strings.HasPrefix(sql, "SELECT HEX(value)"):
		return hex.EncodeToString([]byte(f.settings[settingRe.FindStringSubmatch(sql)[1]])), nil
	case strings.HasPrefix(sql, "SELECT COUNT(*)"):
		return "3\n", nil
	}
	// The fix-up after a restore: apply it to the settings map.
	for _, stmt := range strings.Split(sql, "\n") {
		if m := regexp.MustCompile(`UNHEX\('([0-9a-f]*)'\).*`).FindStringSubmatch(stmt); m != nil {
			v, _ := hex.DecodeString(m[1])
			switch {
			case strings.Contains(stmt, "'network.restored'"):
				f.settings["network.restored"] = string(v)
			case strings.Contains(stmt, "'network.model'"):
				f.settings["network.model"] = string(v)
			}
		}
	}
	return "", nil
}

type fakeUnits struct {
	mu     sync.Mutex
	active []string
	log    []string
}

func (u *fakeUnits) Active(context.Context, []string) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.active), nil
}

func (u *fakeUnits) Stop(_ context.Context, unit string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.log = append(u.log, "stop "+unit)
	return nil
}

func (u *fakeUnits) Start(_ context.Context, unit string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.log = append(u.log, "start "+unit)
	return nil
}

func (u *fakeUnits) Restart(_ context.Context, unit string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.log = append(u.log, "restart "+unit)
	return nil
}

// fakeMongo keeps the open5gs database as one string.
type fakeMongo struct {
	mu   sync.Mutex
	data string
	subs int
}

func (m *fakeMongo) Dump(_ context.Context, w io.Writer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := fmt.Fprintf(w, "%d|%s", m.subs, m.data)
	return err
}

func (m *fakeMongo) Restore(_ context.Context, r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n, data, _ := strings.Cut(string(b), "|")
	_, _ = fmt.Sscan(n, &m.subs)
	m.data = data
	return nil
}

func (m *fakeMongo) Count(context.Context, ...string) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]int{"subscribers": m.subs, "profiles": 0}, nil
}

func (m *fakeMongo) Size(context.Context) (int64, error) { return 100, nil }

type fakeKEK struct{ b []byte }

func (k *fakeKEK) Read(context.Context) ([]byte, error) { return slices.Clone(k.b), nil }
func (k *fakeKEK) Write(_ context.Context, b []byte) error {
	if err := CheckKEK(b); err != nil {
		return err
	}
	k.b = slices.Clone(b)
	return nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o640); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreateInspectRestore(t *testing.T) {
	root := t.TempDir()
	pass := randHex(16)
	kek := randHex(32)
	write(t, root+"/etc/hostname", "core-test\n")
	write(t, root+"/etc/machine-id", "0123456789abcdef\n")
	write(t, root+"/etc/easyopen5gs/easyopen5gs.yaml", "listen: backup-host\n")
	write(t, root+"/etc/easyopen5gs/firewall.nft", "backup firewall\n")
	write(t, root+"/etc/easyopen5gs/credentials/easyopen5gs-kek.cred", "sealed")
	write(t, root+"/etc/easyopen5gs/ue-nat.nft", "v1\n")
	write(t, root+"/var/lib/easyopen5gs/tls/cert.pem", "cert v1\n")
	write(t, root+"/var/lib/easyopen5gs/build/big", "build output\n")
	write(t, root+"/var/lib/easyopen5gs/open5gs-build", "version=1\n")
	write(t, root+"/var/lib/easyopen5gs/open5gs-version", "EasyCore-gOpen5GS 1 @ abc\n")
	write(t, root+"/var/lib/easyopen5gs/net/tx.json", "backup net\n")
	write(t, root+"/etc/open5gs/amf.yaml", "amf v1 # hand edit\n")
	write(t, root+"/etc/open5gs/tls/ca.key", "ca key v1\n")
	write(t, root+"/etc/open5gs/hnet/curve25519-1.key", "suci v1\n")
	write(t, root+"/etc/open5gs/pkg-default/amf.yaml", "package default\n")
	write(t, root+"/etc/chrony/chrony.conf", "chrony v1\n")
	write(t, root+"/etc/chrony/chrony.keys", "not a setting\n")
	write(t, root+"/etc/mongod.conf", "mongod v1\n")
	write(t, root+"/etc/systemd/resolved.conf.d/easyopen5gs-dns.conf", "[Resolve]\n")
	write(t, root+"/var/lib/grafana/grafana.db", "grafana v1")
	write(t, root+"/var/lib/grafana/grafana.db-wal", "grafana wal v1")

	db := &fakeDB{dbs: map[string]string{"easyopen5gs": "users v1"},
		settings: map[string]string{"network.model": `{"a": 1}`}}
	mongo := &fakeMongo{data: "subs v1", subs: 5}
	units := &fakeUnits{active: []string{"open5gs-amfd.service", "easyopen5gs-api.service", "grafana-server.service"}}
	k := &fakeKEK{b: []byte(kek)}
	e := &Engine{Dir: filepath.Join(root, "backups"), Root: root, DB: db, Mongo: mongo, Units: units, KEK: k, Version: "1.0.0", RAMDir: t.TempDir()}
	if err := e.Init(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	var stages []string
	info, err := e.Create(ctx, CreateOptions{Passphrase: pass, CreatedBy: "admin"}, func(p agentapi.BackupProgress) { stages = append(stages, p.Stage) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(info.Name, "easyopen5gs-core-test-") || info.Kind != backupfmt.KindFull || info.Counts["subscribers"] != 5 ||
		info.Counts["users"] != 3 || info.SHA256 == "" {
		t.Fatalf("info %+v", info)
	}
	if !slices.Contains(stages, "databases") || !slices.Contains(stages, "archive") {
		t.Fatalf("stages %v", stages)
	}
	raw, _ := os.ReadFile(filepath.Join(e.Dir, info.Name))
	if bytes.Contains(raw, []byte(kek)) || bytes.Contains(raw, []byte("subs v1")) || bytes.Contains(raw, []byte("suci v1")) {
		t.Fatal("plaintext in the backup file")
	}
	// Nothing in clear is left in the work area.
	if ents, _ := os.ReadDir(e.dir("work")); len(ents) != 0 {
		t.Fatalf("work area not cleaned: %v", ents)
	}
	list, _ := e.List()
	if len(list) != 1 || list[0].Name != info.Name || list[0].CreatedBy != "admin" {
		t.Fatalf("list %+v", list)
	}

	// The archive holds what it should.
	f, _ := os.Open(filepath.Join(e.Dir, info.Name))
	r, err := backupfmt.Open(f, pass)
	if err != nil {
		t.Fatal(err)
	}
	if h := r.Manifest().Host; h == nil || h.Open5GSBuild != "EasyCore-gOpen5GS 1 @ abc" {
		t.Fatalf("host facts %+v", h)
	}
	got := map[string]string{}
	for {
		en, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(en.Body)
		got[en.Header.Name] = string(b)
	}
	f.Close()
	if got[kekEntry] != kek || !strings.Contains(got["databases/easyopen5gs.sql"], "SCHEMA-ONLY sessions,job_events") ||
		got[mongoEntry] != "5|subs v1" || got["files/etc/open5gs/hnet/curve25519-1.key"] != "suci v1\n" ||
		got["files/etc/open5gs/tls/ca.key"] != "ca key v1\n" || got["files/etc/mongod.conf"] != "mongod v1\n" ||
		got["files/etc/chrony/chrony.conf"] != "chrony v1\n" || got["sqlite/var/lib/grafana/grafana.db-wal"] != "grafana wal v1" {
		t.Fatalf("archive %v", keys(got))
	}
	for n := range got {
		if strings.Contains(n, "credentials") || strings.Contains(n, "/build") || strings.Contains(n, "open5gs-build") ||
			strings.Contains(n, "pkg-default") || strings.Contains(n, "chrony.keys") {
			t.Fatalf("%s should not be backed up", n)
		}
	}

	// Inspect.
	if _, err := e.Inspect(ctx, "", info.Name, "wrong passphrase!"); !errors.Is(err, backupfmt.ErrPassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	ins, err := e.Inspect(ctx, "", info.Name, pass)
	if err != nil {
		t.Fatal(err)
	}
	if !ins.Host.SameHostname || ins.Manifest.Counts["databases"] != 1 || ins.Changes.FilesChanged != 0 || ins.Changes.FilesUnchanged == 0 {
		t.Fatalf("inspection %+v", ins)
	}
	// A closed preview drops its staged copy at once.
	if err := e.DiscardStage(ins.Stage); err != nil {
		t.Fatal(err)
	}

	// A backup made to an age public key opens with the identity only.
	identity, pub, err := backupfmt.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Create(ctx, CreateOptions{Passphrase: pass, Recipient: pub}, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("both a passphrase and a key: %v", err)
	}
	keyed, err := e.Create(ctx, CreateOptions{Recipient: pub, CreatedBy: "schedule"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Inspect(ctx, "", keyed.Name, pass); !errors.Is(err, backupfmt.ErrPassphrase) {
		t.Fatalf("passphrase on a key backup: %v", err)
	}
	kins, err := e.Inspect(ctx, "", keyed.Name, identity)
	if err != nil {
		t.Fatal(err)
	}
	if kins.Manifest.CreatedBy != "schedule" || kins.Manifest.Counts["databases"] != 1 {
		t.Fatalf("inspection %+v", kins)
	}
	if err := e.DiscardStage(kins.Stage); err != nil {
		t.Fatal(err)
	}
	if err := e.Delete(keyed.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := e.getStage(ins.Stage); !errors.Is(err, ErrNotFound) {
		t.Fatalf("discarded stage still there: %v", err)
	}
	if left, _ := os.ReadDir(e.dir("staging")); len(left) != 0 {
		t.Fatalf("staging not emptied: %d entries", len(left))
	}
	if err := e.DiscardStage(ins.Stage); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second discard: %v", err)
	}
	if ins, err = e.Inspect(ctx, "", info.Name, pass); err != nil {
		t.Fatal(err)
	}

	// The host changes after the backup.
	write(t, root+"/etc/easyopen5gs/ue-nat.nft", "v2\n")
	write(t, root+"/etc/easyopen5gs/easyopen5gs.yaml", "listen: this-host\n")
	write(t, root+"/var/lib/easyopen5gs/net/tx.json", "host net\n")
	write(t, root+"/var/lib/easyopen5gs/open5gs-build", "version=2\n")
	write(t, root+"/etc/open5gs/amf.yaml", "amf v2\n")
	if err := os.Remove(root + "/etc/open5gs/hnet/curve25519-1.key"); err != nil {
		t.Fatal(err)
	}
	// A key made after the backup: the restore removes its file (hnet is
	// mirrored), while an extra file elsewhere stays.
	write(t, root+"/etc/open5gs/hnet/eo5gs-hnet-2-x25519.key", "key made later\n")
	write(t, root+"/etc/open5gs/extra.yaml", "extra\n")
	// A new host lacks the resolver drop-in's directory.
	if err := os.RemoveAll(root + "/etc/systemd/resolved.conf.d"); err != nil {
		t.Fatal(err)
	}
	write(t, root+"/etc/chrony/chrony.conf", "chrony v2\n")
	write(t, root+"/var/lib/grafana/grafana.db", "grafana v2")
	write(t, root+"/var/lib/grafana/grafana.db-shm", "shm")
	db.dbs["easyopen5gs"] = "users v2"
	mongo.data, mongo.subs = "subs v2", 7
	db.settings["network.model"] = `{"a": 2}`
	k.b = []byte(randHex(32))

	// The preview shows what the restore changes.
	if err := e.DiscardStage(ins.Stage); err != nil {
		t.Fatal(err)
	}
	if ins, err = e.Inspect(ctx, "", info.Name, pass); err != nil {
		t.Fatal(err)
	}
	ch := ins.Changes
	if ch.FilesAdded != 2 || ch.FilesChanged != 3 || ch.FilesKept != 3 || ch.FilesRemoved != 1 || !slices.Contains(ch.Paths, "/etc/open5gs/hnet/curve25519-1.key") ||
		!slices.Contains(ch.Paths, "/etc/open5gs/hnet/eo5gs-hnet-2-x25519.key") ||
		!slices.Equal(ch.Restart, []string{"chrony.service", "systemd-resolved.service"}) || ch.HostBuild != "EasyCore-gOpen5GS 1 @ abc" {
		t.Fatalf("changes %+v", ch)
	}
	if i := slices.IndexFunc(ch.Counts, func(c agentapi.BackupCount) bool { return c.Key == "subscribers" }); i < 0 || ch.Counts[i].Backup != 5 || ch.Counts[i].Host != 7 {
		t.Fatalf("counts %+v", ch.Counts)
	}

	if _, err := e.StartRestore(agentapi.RestoreStartRequest{Stage: ins.Stage, Passphrase: pass, ConfirmHostname: "other", Actor: "admin"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong host name: %v", err)
	}
	// A host without the core software is refused.
	_ = os.Rename(root+"/var/lib/easyopen5gs/open5gs-build", root+"/stamp")
	if _, err := e.StartRestore(agentapi.RestoreStartRequest{Stage: ins.Stage, Passphrase: pass, ConfirmHostname: "core-test", Actor: "admin"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no build stamp: %v", err)
	}
	_ = os.Rename(root+"/stamp", root+"/var/lib/easyopen5gs/open5gs-build")
	started, err := e.StartRestore(agentapi.RestoreStartRequest{Stage: ins.Stage, Passphrase: pass, ConfirmHostname: "core-test", Actor: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	var st *agentapi.RestoreStatus
	for i := 0; i < 600; i++ {
		st, _ = e.Status()
		if st != nil && st.State != agentapi.RestoreRunning {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st == nil || st.State != agentapi.RestoreAwaitingDeploy {
		t.Fatalf("restore status %+v", st)
	}
	if !CheckToken(st, started.Token) || CheckToken(st, "nope") {
		t.Fatal("token check")
	}
	if !strings.HasSuffix(st.SafetyCopy, "-pre-restore.easyopen5gs-backup") || !st.NetworkPending {
		t.Fatalf("status %+v", st)
	}
	// Restored.
	if read(t, root+"/etc/easyopen5gs/ue-nat.nft") != "v1\n" || read(t, root+"/etc/open5gs/amf.yaml") != "amf v1 # hand edit\n" ||
		read(t, root+"/etc/open5gs/hnet/curve25519-1.key") != "suci v1\n" || read(t, root+"/etc/chrony/chrony.conf") != "chrony v1\n" ||
		read(t, root+"/var/lib/grafana/grafana.db") != "grafana v1" || db.dbs["easyopen5gs"] != "users v1" ||
		mongo.data != "subs v1" || mongo.subs != 5 || string(k.b) != kek {
		t.Fatal("not restored")
	}
	if _, err := os.Stat(root + "/var/lib/grafana/grafana.db-shm"); err == nil {
		t.Fatal("stale shm left")
	}
	if fi, err := os.Stat(root + "/etc/systemd/resolved.conf.d"); err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("the directory of a single-file source: %v %v", fi, err)
	}
	if _, err := os.Stat(root + "/etc/open5gs/hnet/eo5gs-hnet-2-x25519.key"); err == nil {
		t.Fatal("a SUCI key file the backup lacks was left")
	}
	if read(t, root+"/etc/open5gs/extra.yaml") != "extra\n" {
		t.Fatal("a file outside the mirrored directories was removed")
	}
	// Kept from this host.
	if read(t, root+"/etc/easyopen5gs/easyopen5gs.yaml") != "listen: this-host\n" || read(t, root+"/var/lib/easyopen5gs/net/tx.json") != "host net\n" ||
		read(t, root+"/etc/easyopen5gs/credentials/easyopen5gs-kek.cred") != "sealed" || read(t, root+"/var/lib/easyopen5gs/open5gs-build") != "version=2\n" {
		t.Fatal("host-bound files were replaced")
	}
	if db.settings["network.model"] != `{"a": 2}` || !strings.Contains(db.settings["network.restored"], `"model":{"a":1}`) {
		t.Fatalf("network settings %v", db.settings)
	}
	wantUnits := []string{"stop easyopen5gs-api.service", "stop open5gs-amfd.service", "stop grafana-server.service",
		"restart chrony.service", "restart systemd-resolved.service", "start open5gs-amfd.service", "start grafana-server.service", "start easyopen5gs-api.service"}
	if !slices.Equal(units.log, wantUnits) {
		t.Fatalf("units %v", units.log)
	}
	if _, err := e.getStage(ins.Stage); err == nil {
		t.Fatal("stage kept after the restore")
	}

	// easyopen5gs-api reports the deployment.
	if _, err := e.Report(agentapi.RestoreReport{ID: st.ID, State: agentapi.RestoreDeploying, DeployJobID: 7}); err != nil {
		t.Fatal(err)
	}
	st, err = e.Report(agentapi.RestoreReport{ID: st.ID, State: agentapi.RestoreDone, Detail: "deployed"})
	if err != nil || st.State != agentapi.RestoreDone || st.DeployJobID != 7 || st.Finished == nil {
		t.Fatalf("report %+v %v", st, err)
	}

	// Pruning keeps safety copies apart.
	for i := 0; i < 2; i++ {
		e.Now = func() time.Time { return time.Now().Add(time.Duration(i+1) * time.Hour) }
		if _, err := e.Create(ctx, CreateOptions{Passphrase: pass}, nil); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := e.Prune(backupfmt.KindFull, 1)
	if err != nil || len(removed) != 2 {
		t.Fatalf("pruned %v %v", removed, err)
	}
	list, _ = e.List()
	if len(list) != 2 || list[1].Label != "pre-restore" {
		t.Fatalf("after prune %+v", list)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestUploadAndStore(t *testing.T) {
	e := &Engine{Dir: t.TempDir()}
	if err := e.Init(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Upload(strings.NewReader(strings.Repeat("x", 100)), 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("limit: %v", err)
	}
	up, err := e.Upload(strings.NewReader("age-encryption.org/v1\nhello"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	f, err := e.Open("", up.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := e.Open("", "../../etc/passwd"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad id: %v", err)
	}
	if _, err := e.Open("../x.easyopen5gs-backup", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad name: %v", err)
	}
	name := backupfmt.FileName(backupfmt.KindSubscribers, "h", time.Now())
	if _, err := e.Store(agentapi.BackupInfo{Name: name}, strings.NewReader("plain text"), 1<<20); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plaintext stored: %v", err)
	}
	info, err := e.Store(agentapi.BackupInfo{Name: name, Counts: map[string]int{"subscribers": 2}}, strings.NewReader("age-encryption.org/v1\nxx"), 1<<20)
	if err != nil || info.Kind != backupfmt.KindSubscribers || info.Size != 24 {
		t.Fatalf("store %+v %v", info, err)
	}
	if _, err := e.Store(agentapi.BackupInfo{Name: backupfmt.FileName(backupfmt.KindFull, "h", time.Now())}, strings.NewReader("age-encryption.org/v1\n"), 1<<20); !errors.Is(err, ErrInvalid) {
		t.Fatalf("full backup stored from outside: %v", err)
	}
	if err := e.Delete(name); err != nil {
		t.Fatal(err)
	}
	// The sweeper removes uploads nobody used for uploadTTL.
	old := time.Now().Add(-uploadTTL - time.Minute)
	if err := os.Chtimes(e.dir("uploads")+"/"+up.ID+".upload", old, old); err != nil {
		t.Fatal(err)
	}
	fresh, err := e.Upload(strings.NewReader("age-encryption.org/v1\nfresh"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	e.Sweep()
	if _, err := e.Open("", up.ID); err == nil {
		t.Fatal("old upload survived the sweep")
	}
	if err := e.DeleteUpload(fresh.ID); err != nil {
		t.Fatalf("fresh upload swept: %v", err)
	}
}
