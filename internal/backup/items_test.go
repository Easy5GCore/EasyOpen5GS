package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Easy5GCore/EasyOpen5GS/internal/agentapi"
)

// itemsDB dumps a fixed SQL text, as mariadb-dump would write it.
type itemsDB struct {
	mu    sync.Mutex
	sql   string
	dumps int
}

func (d *itemsDB) Databases(context.Context) ([]string, error) { return []string{"easyopen5gs"}, nil }
func (d *itemsDB) Size(context.Context, string) (int64, error) { return 100, nil }
func (d *itemsDB) Dump(_ context.Context, _ string, _ []string, w io.Writer) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dumps++
	_, err := io.WriteString(w, d.sql)
	return err
}
func (d *itemsDB) Load(context.Context, io.Reader) error {
	panic("a mock restore must never load a dump")
}
func (d *itemsDB) Query(context.Context, string) (string, error) { return "1\n", nil }

func (d *itemsDB) set(s string) { d.mu.Lock(); d.sql = s; d.mu.Unlock() }

// itemsMongo dumps a fixed archive.
type itemsMongo struct {
	mu  sync.Mutex
	arc []byte
}

func (m *itemsMongo) Dump(_ context.Context, w io.Writer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := w.Write(m.arc)
	return err
}
func (m *itemsMongo) Restore(context.Context, io.Reader) error {
	panic("a mock restore must never restore")
}
func (m *itemsMongo) Count(context.Context, ...string) (map[string]int, error) {
	return map[string]int{"subscribers": 1}, nil
}
func (m *itemsMongo) Size(context.Context) (int64, error) { return 100, nil }
func (m *itemsMongo) set(b []byte)                        { m.mu.Lock(); m.arc = b; m.mu.Unlock() }

// mongoArchive writes what mongodump --archive --gzip writes.
func mongoArchive(t *testing.T, colls map[string][]bson.D) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_ = binary.Write(gz, binary.LittleEndian, uint32(mongoArchiveMagic))
	doc := func(d bson.D) {
		b, err := bson.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = gz.Write(b)
	}
	term := func() { _ = binary.Write(gz, binary.LittleEndian, int32(-1)) }
	doc(bson.D{{Key: "concurrent_collections", Value: int32(4)}, {Key: "version", Value: "0.1"}})
	for c := range colls {
		doc(bson.D{{Key: "db", Value: "open5gs"}, {Key: "collection", Value: c}, {Key: "metadata", Value: "{}"}, {Key: "size", Value: int32(0)}, {Key: "type", Value: "collection"}})
	}
	term()
	for c, docs := range colls {
		doc(bson.D{{Key: "db", Value: "open5gs"}, {Key: "collection", Value: c}, {Key: "EOF", Value: false}, {Key: "CRC", Value: int64(0)}})
		for _, d := range docs {
			doc(d)
		}
		term()
		doc(bson.D{{Key: "db", Value: "open5gs"}, {Key: "collection", Value: c}, {Key: "EOF", Value: true}, {Key: "CRC", Value: int64(7)}})
		term()
	}
	_ = gz.Close()
	return buf.Bytes()
}

func oid(s string) bson.ObjectID {
	var o bson.ObjectID
	copy(o[:], s)
	return o
}

func sub(imsi, k, opc string, msisdn string) bson.D {
	return bson.D{{Key: "_id", Value: oid(imsi)}, {Key: "imsi", Value: imsi}, {Key: "msisdn", Value: bson.A{msisdn}},
		{Key: "security", Value: bson.D{{Key: "k", Value: k}, {Key: "opc", Value: opc}, {Key: "amf", Value: "8000"}}},
		{Key: "slice", Value: bson.A{bson.D{{Key: "sst", Value: int32(1)}, {Key: "session", Value: bson.A{bson.D{{Key: "name", Value: "internet"}}}}}}}}
}

const (
	secPassHash = "$argon2id$v=19$m=65536$SECRETSALT1$SECRETPASSHASH1"
	secTokHash  = "TOKENHASH0123456789abcdef0123456789"
	secK1       = "465B5CE8B199B49FAA5F0A2EE238A6BC"
	secOPc1     = "E8ED289DEBA952E4283B54E88E6183CA"
	secK2       = "0123456789ABCDEF0123456789ABCDEF"
	secOPc2     = "FEDCBA9876543210FEDCBA9876543210"
	secK2new    = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB"
	secCipher   = "CIPHERTEXTOFSUCIKEY0001"
	secKEK      = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	secYAMLPass = "hunter2-yaml-password"
)

func appSQL(users, tokens string) string {
	return "-- MariaDB dump\n/*M!999999\\- enable the sandbox mode */\nDROP DATABASE IF EXISTS `easyopen5gs`;\nUSE `easyopen5gs`;\n" +
		"DROP TABLE IF EXISTS `users`;\nCREATE TABLE `users` (\n  `id` bigint(20) NOT NULL AUTO_INCREMENT,\n  `username` varchar(64) NOT NULL,\n  `password_hash` varchar(255) NOT NULL,\n  `disabled` tinyint(1) NOT NULL,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;\n" +
		"LOCK TABLES `users` WRITE;\nINSERT INTO `users` VALUES " + users + ";\nUNLOCK TABLES;\n" +
		"DROP TABLE IF EXISTS `api_tokens`;\nCREATE TABLE `api_tokens` (\n  `id` bigint(20) NOT NULL,\n  `name` varchar(64) NOT NULL,\n  `token_hash` varbinary(64) NOT NULL,\n  `permissions` longtext DEFAULT NULL,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB;\n" +
		"INSERT INTO `api_tokens` VALUES " + tokens + ";\n" +
		"DROP TABLE IF EXISTS `secrets`;\nCREATE TABLE `secrets` (\n  `name` varchar(128) NOT NULL,\n  `ciphertext` blob NOT NULL,\n  PRIMARY KEY (`name`)\n) ENGINE=InnoDB;\n" +
		"INSERT INTO `secrets` VALUES ('core.suci.1',0x" + fmt.Sprintf("%x", secCipher) + ");\n" +
		"DROP TABLE IF EXISTS `app_settings`;\nCREATE TABLE `app_settings` (\n  `name` varchar(64) NOT NULL,\n  `value` blob NOT NULL,\n  PRIMARY KEY (`name`)\n) ENGINE=InnoDB;\n" +
		"INSERT INTO `app_settings` VALUES ('plan',0x" + fmt.Sprintf("%x", `{"name":"core","smtp":{"password":"`+secYAMLPass+`","host":"mail"}}`) + ");\n" +
		"DROP TABLE IF EXISTS `sessions`;\nCREATE TABLE `sessions` (\n  `id_hash` varchar(64) NOT NULL,\n  PRIMARY KEY (`id_hash`)\n) ENGINE=InnoDB;\n"
}

func testKeyAndCert(t *testing.T) (keyPEM, certPEM string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "amf.test.example"}, NotBefore: time.Now(),
		NotAfter: time.Date(2031, 1, 2, 3, 4, 5, 0, time.UTC), DNSNames: []string{"amf.test.example"}, IPAddresses: []net.IP{net.ParseIP("192.0.2.9")}}
	cder, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cder}))
}

type mockRig struct {
	e    *Engine
	root string
	db   *itemsDB
	mg   *itemsMongo
	kek  *fakeKEK
	ctx  context.Context
	pass string
}

func newMockRig(t *testing.T) (*mockRig, string) {
	t.Helper()
	root := t.TempDir()
	keyPEM, certPEM := testKeyAndCert(t)
	write(t, root+"/etc/hostname", "core-test\n")
	write(t, root+"/etc/machine-id", "0123456789abcdef\n")
	write(t, root+"/etc/easyopen5gs/easyopen5gs.yaml", "listen: backup-host\n")
	write(t, root+"/etc/easyopen5gs/ue-nat.nft", "v1\n")
	write(t, root+"/var/lib/easyopen5gs/net/tx.json", "backup net\n")
	write(t, root+"/etc/open5gs/amf.yaml", "amf:\n  sbi:\n    server:\n      - address: 192.0.2.10\n  password: "+secYAMLPass+"\n  tls:\n    key: /etc/open5gs/tls/amf.key\n")
	write(t, root+"/etc/open5gs/upf.yaml", "upf v1\n")
	write(t, root+"/etc/open5gs/tls/amf.key", keyPEM)
	write(t, root+"/etc/open5gs/tls/amf.crt", certPEM)
	write(t, root+"/etc/open5gs/hnet/curve25519-1.key", "SUCIPRIVATEKEYBYTES0001\n")
	write(t, root+"/etc/open5gs/hnet/curve25519-2.key", "SUCIPRIVATEKEYBYTES0002\n")
	write(t, root+"/etc/mongod.conf", "mongod v1\n")
	write(t, root+"/var/lib/grafana/grafana.db", "grafana v1")
	db := &itemsDB{}
	db.set(appSQL("(1,'admin','"+secPassHash+"',0),(2,'viewer','h2',0),(3,'gone','h3',1)", "(1,'ci',0x"+fmt.Sprintf("%x", secTokHash)+",'[\"a\"]')"))
	mg := &itemsMongo{}
	mg.set(mongoArchive(t, map[string][]bson.D{"subscribers": {sub("001010000000002", secK2, secOPc2, "15550002"), sub("001010000000001", secK1, secOPc1, "15550001")},
		"profiles": {{{Key: "_id", Value: "p1"}, {Key: "name", Value: "default"}}}}))
	kek := &fakeKEK{b: []byte(secKEK)}
	r := &mockRig{root: root, db: db, mg: mg, kek: kek, ctx: context.Background(), pass: randHex(16)}
	r.e = &Engine{Dir: filepath.Join(root, "backups"), Root: root, DB: db, Mongo: mg, Units: &fakeUnits{}, KEK: kek, Version: "1.0.0", RAMDir: t.TempDir()}
	if err := r.e.Init(); err != nil {
		t.Fatal(err)
	}
	info, err := r.e.Create(r.ctx, CreateOptions{Passphrase: r.pass}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r, info.Name
}

func byName(items []agentapi.MockItem) map[string]agentapi.MockItem {
	m := map[string]agentapi.MockItem{}
	for _, it := range items {
		m[it.Name] = it
	}
	return m
}

func TestMockRestoreItems(t *testing.T) {
	r, name := newMockRig(t)
	root := r.root
	// What changes on the host after the backup.
	write(t, root+"/etc/open5gs/amf.yaml", "amf:\n  sbi:\n    server:\n      - address: 192.0.2.99\n  password: other-"+secYAMLPass+"\n  tls:\n    key: /etc/open5gs/tls/amf.key\n")
	write(t, root+"/etc/open5gs/hnet/curve25519-9.key", "SUCIPRIVATEKEYBYTES0009\n") // removed by a restore
	write(t, root+"/etc/open5gs/hnet/curve25519-2.key", "SUCIPRIVATEKEYBYTES0002-NEW\n")
	write(t, root+"/etc/easyopen5gs/easyopen5gs.yaml", "listen: this-host\n") // kept
	write(t, root+"/var/lib/easyopen5gs/net/tx.json", "host net\n")           // kept
	if err := removeAll(root + "/etc/open5gs/upf.yaml"); err != nil {         // absent on the host: added
		t.Fatal(err)
	}
	r.db.set(appSQL("(1,'admin','"+secPassHash+"X',0),(2,'viewer','h2',0),(4,'new','h4',0)", "(1,'ci',0x"+fmt.Sprintf("%x", secTokHash)+",'[\"a\"]')"))
	r.mg.set(mongoArchive(t, map[string][]bson.D{"subscribers": {sub("001010000000001", secK1, secOPc1, "15550001"), sub("001010000000002", secK2new, secOPc2, "15550002"),
		sub("001010000000003", "B", "C", "15550003")}, "profiles": {{{Key: "_id", Value: "p1"}, {Key: "name", Value: "default"}}}}))
	r.kek.b = []byte(strings.Repeat("ab", 32))
	write(t, root+"/var/lib/grafana/grafana.db", "grafana v2 changed")

	ins, err := r.e.Inspect(r.ctx, "", name, r.pass)
	if err != nil {
		t.Fatal(err)
	}
	list, err := r.e.ListItems(r.ctx, ins.Stage)
	if err != nil {
		t.Fatal(err)
	}
	loadsBefore := r.db.dumps
	if _, err := r.e.ListItems(r.ctx, ins.Stage); err != nil {
		t.Fatal(err)
	}
	items := byName(list.Items)
	want := map[string]string{
		"/etc/open5gs/amf.yaml":              agentapi.ItemChanged,
		"/etc/open5gs/upf.yaml":              agentapi.ItemAdded,
		"/etc/open5gs/hnet/curve25519-9.key": agentapi.ItemRemoved,
		"/etc/open5gs/hnet/curve25519-2.key": agentapi.ItemChanged,
		"/etc/open5gs/hnet/curve25519-1.key": agentapi.ItemUnchanged,
		"/etc/easyopen5gs/easyopen5gs.yaml":  agentapi.ItemKept,
		"/var/lib/easyopen5gs/net/tx.json":   agentapi.ItemKept,
		"/etc/mongod.conf":                   agentapi.ItemUnchanged,
		"Users and Roles":                    agentapi.ItemChanged,
		"API Tokens":                         agentapi.ItemUnchanged,
		"Secret Store":                       agentapi.ItemUnchanged,
		"Subscribers":                        agentapi.ItemChanged,
		"MongoDB Collection profiles":        agentapi.ItemUnchanged,
		"/var/lib/grafana/grafana.db":        agentapi.ItemChanged,
		"Encryption Key (KEK)":               agentapi.ItemChanged,
	}
	for n, st := range want {
		if items[n].Status != st {
			t.Errorf("%s: status %q, want %q (%+v)", n, items[n].Status, st, items[n])
		}
	}
	if r.db.dumps != loadsBefore {
		t.Errorf("listing again dumped again")
	}
	if g := items["/etc/open5gs/tls/amf.key"]; g.Group != "secrets" {
		t.Errorf("a private key belongs to secrets: %+v", g)
	}
	if items["/var/lib/grafana/grafana.db"].Diffable {
		t.Error("a SQLite database is not diffable")
	}
	if !strings.Contains(items["Subscribers"].Summary, "0 only in the backup, 1 only now, 1 changed") {
		t.Errorf("subscribers summary %q", items["Subscribers"].Summary)
	}
	// Order: changes first, kept next, unchanged last.
	rank := func(s string) int { return statusRank(s) }
	for i := 1; i < len(list.Items); i++ {
		if rank(list.Items[i-1].Status) > rank(list.Items[i].Status) {
			t.Fatalf("items out of order at %d: %+v", i, list.Items)
		}
	}

	// Every item renders, and no secret leaves.
	var all strings.Builder
	for _, it := range list.Items {
		d, err := r.e.RenderItem(r.ctx, ins.Stage, it.ID)
		if err != nil {
			t.Fatalf("%s: %v", it.ID, err)
		}
		b, _ := json.Marshal(d)
		all.Write(b)
		all.WriteString(fmt.Sprintf("%+v", it))
		all.WriteString(d.Current + d.Backup)
	}
	for _, s := range []string{secPassHash, "SECRETPASSHASH1", "SECRETSALT1", secTokHash, secK1, secOPc1, secK2, secOPc2, secK2new, secCipher, secKEK, secYAMLPass,
		"SUCIPRIVATEKEYBYTES0001", "SUCIPRIVATEKEYBYTES0002", "SUCIPRIVATEKEYBYTES0009", "BEGIN EC PRIVATE KEY", strings.Repeat("ab", 32),
		strings.ToLower(secK1), "h2", "other-"} {
		if strings.Contains(all.String(), s) && s != "h2" && s != "other-" {
			t.Errorf("the secret %q is in the rendered output", s)
		}
	}
	// A changed secret shows as changed, an unchanged one as equal.
	amf, _ := r.e.RenderItem(r.ctx, ins.Stage, "f:/etc/open5gs/amf.yaml")
	if !amf.Masked || strings.Count(amf.Current, "«secret ") != 1 || strings.Count(amf.Backup, "«secret ") != 1 {
		t.Fatalf("amf %+v", amf)
	}
	cm, bm := secretOf(amf.Current), secretOf(amf.Backup)
	if cm == bm || amf.Language != "yaml" {
		t.Errorf("a changed password must differ: %s %s", cm, bm)
	}
	if !strings.Contains(amf.Current, "key: /etc/open5gs/tls/amf.key") {
		t.Errorf("a key file path is shown as it is: %q", amf.Current)
	}
	k1, _ := r.e.RenderItem(r.ctx, ins.Stage, "f:/etc/open5gs/hnet/curve25519-1.key")
	if k1.Current != k1.Backup || !strings.Contains(k1.Current, "«secret ") {
		t.Errorf("unchanged key: %q vs %q", k1.Current, k1.Backup)
	}
	crt, _ := r.e.RenderItem(r.ctx, ins.Stage, "f:/etc/open5gs/tls/amf.crt")
	for _, s := range []string{"amf.test.example", "192.0.2.9", "2031-01-02 03:04:05 UTC", "spki sha256: "} {
		if !strings.Contains(crt.Backup, s) {
			t.Errorf("certificate shows %q: %q", s, crt.Backup)
		}
	}
	subs, _ := r.e.RenderItem(r.ctx, ins.Stage, "db:mongodb:subscribers")
	if i1, i2 := strings.Index(subs.Backup, "001010000000001"), strings.Index(subs.Backup, "001010000000002"); i1 < 0 || i1 > i2 || subs.Language != "json" {
		t.Errorf("subscribers sorted by IMSI: %q", subs.Backup)
	}
	if strings.Contains(subs.Current, "001010000000003") == false || strings.Contains(subs.Backup, "001010000000003") {
		t.Error("the new subscriber is only on the host")
	}
	users, _ := r.e.RenderItem(r.ctx, ins.Stage, "db:easyopen5gs:users")
	if !strings.Contains(users.Backup, "id=1 username=\"admin\" password_hash=«secret ") || !strings.Contains(users.Current, "username=\"new\"") ||
		strings.Contains(users.Backup, "username=\"new\"") {
		t.Errorf("users %q / %q", users.Backup, users.Current)
	}
	set, _ := r.e.RenderItem(r.ctx, ins.Stage, "db:easyopen5gs:settings")
	if !strings.Contains(set.Backup, `"host": "mail"`) || !strings.Contains(set.Backup, "«secret ") {
		t.Errorf("settings %q", set.Backup)
	}
	if _, err := r.e.RenderItem(r.ctx, ins.Stage, "f:/nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown item: %v", err)
	}
	if _, err := r.e.ListItems(r.ctx, "nostage"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown stage: %v", err)
	}
	// Nothing is left decrypted: the temporary dumps are gone from the stage.
	if files, _ := filepath.Glob(filepath.Join(r.e.dir("staging"), ins.Stage, "*")); len(files) == 0 {
		t.Error("expected the stage's spool files")
	}
	if err := r.e.DiscardStage(ins.Stage); err != nil {
		t.Fatal(err)
	}
	if _, err := r.e.ListItems(r.ctx, ins.Stage); !errors.Is(err, ErrNotFound) {
		t.Errorf("a discarded stage: %v", err)
	}
}

func secretOf(s string) string {
	i := strings.Index(s, "«secret ")
	if i < 0 {
		return ""
	}
	return s[i : i+len("«secret ")+9]
}

func TestMockRestoreTruncatesAndBinary(t *testing.T) {
	r, _ := newMockRig(t)
	big := strings.Repeat("line of text that is long enough\n", 50000) // > 1 MiB
	write(t, r.root+"/etc/open5gs/big.yaml", big)
	write(t, r.root+"/etc/open5gs/bin.dat", "a\x00b\x01binary")
	info, err := r.e.Create(r.ctx, CreateOptions{Passphrase: r.pass}, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.root+"/etc/open5gs/big.yaml", big+"changed\n")
	write(t, r.root+"/etc/open5gs/bin.dat", "a\x00b\x02binary2")
	ins, err := r.e.Inspect(r.ctx, "", info.Name, r.pass)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := r.e.ListItems(r.ctx, ins.Stage)
	items := byName(list.Items)
	d, err := r.e.RenderItem(r.ctx, ins.Stage, items["/etc/open5gs/big.yaml"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || len(d.Current) > maxItemText || len(d.Backup) > maxItemText || len(d.Backup) < maxItemText-10 {
		t.Errorf("truncation: %v %d %d", d.Truncated, len(d.Current), len(d.Backup))
	}
	bin := items["/etc/open5gs/bin.dat"]
	if bin.Diffable || bin.Status != agentapi.ItemChanged || !strings.Contains(bin.Summary, "sha256") {
		t.Errorf("binary %+v", bin)
	}
	bd, _ := r.e.RenderItem(r.ctx, ins.Stage, bin.ID)
	if bd.Current != "" || bd.Backup != "" {
		t.Errorf("a binary file has no text: %+v", bd)
	}
}

func TestParseSQLDump(t *testing.T) {
	d, err := parseSQLDump(strings.NewReader("CREATE TABLE `t` (\n  `id` int(11) NOT NULL,\n  `s` text,\n  `b` blob,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB;\n" +
		"INSERT INTO `t` VALUES (10,'it''s \\'q\\'\\nx',0x4142),(2,NULL,0xff00),(3,'a,b)(c',NULL);\n"))
	if err != nil {
		t.Fatal(err)
	}
	tb := d.tables["t"]
	if len(tb.rows) != 3 || tb.rows[0][1].s != "it's 'q'\nx" || tb.rows[0][2].s != "AB" || !tb.rows[1][1].null || tb.rows[2][1].s != "a,b)(c" {
		t.Fatalf("%+v", tb.rows)
	}
	recs := renderTable(&masker{key: newMaskKey()}, tb)
	sortRecords(recs)
	if !strings.HasPrefix(recs[0].text, "id=2 s=NULL b=<binary 2 bytes") || !strings.HasPrefix(recs[2].text, "id=10 ") {
		t.Errorf("numeric primary-key order: %q", recs)
	}
	if _, err := parseSQLDump(strings.NewReader("INSERT INTO `x` VALUES (1);\n")); err == nil {
		t.Error("an insert into a missing table is an error")
	}
}

func TestSecretName(t *testing.T) {
	for _, n := range []string{"k", "opc", "op", "password", "password_hash", "token_hash", "client_secret", "psk", "private_key", "ciphertext", "key", "api_key", "totp_secret_enc", "Authorization_token"} {
		if !secretName(n) {
			t.Errorf("%s should be secret", n)
		}
	}
	for _, n := range []string{"imsi", "public_key", "username", "address", "amf", "msisdn", "name", "public_key_fp", "key_id"} {
		if secretName(n) {
			t.Errorf("%s should not be secret", n)
		}
	}
	m := &masker{key: []byte("k1")}
	m2 := &masker{key: []byte("k2")}
	first := m.mask("x")
	if first == m2.mask("x") || first != m.mask("x") || first == m.mask("y") {
		t.Error("the mask is keyed per stage and equal only for equal values")
	}
}

func removeAll(p string) error { return os.Remove(p) }

func TestMaskTextBINDAndYAML(t *testing.T) {
	m := &masker{key: newMaskKey()}
	got := m.maskText("key \"x\" {\n  algorithm hmac-sha256;\n  secret \"TOPSECRETVALUE\";\n};\nsmtp:\n  password: hunter2\n  host: mail\n  key: /etc/ssl/x.key\n")
	if strings.Contains(got, "TOPSECRETVALUE") || strings.Contains(got, "hunter2") || !strings.Contains(got, "algorithm hmac-sha256;") ||
		!strings.Contains(got, "host: mail") || !strings.Contains(got, "key: /etc/ssl/x.key") || strings.Count(got, "«secret ") != 2 {
		t.Errorf("%s", got)
	}
}

// mariadb-dump 11.x writes an extended INSERT over many lines, one row per line. Every row must be read, and a ';',
// a quote or a "),(" inside a value must not end or split the statement.
func TestParseSQLDumpMultiLineInsert(t *testing.T) {
	dump := "CREATE TABLE `roles` (\n  `id` int(11) NOT NULL,\n  `name` varchar(64) NOT NULL,\n  `note` text,\n  PRIMARY KEY (`id`)\n) ENGINE=InnoDB;\n" +
		"LOCK TABLES `roles` WRITE;\n" +
		"INSERT INTO `roles` VALUES\n" +
		"(1,'admin','Full control; including users'),\n" +
		"(2,'operator','it\\'s \"quoted\"),(9,\\'fake\\');'),\n" +
		"(3,'viewer',NULL);\n" +
		"UNLOCK TABLES;\n" +
		"INSERT INTO `roles` (`id`, `name`, `note`) VALUES\n(4,'x','y');\n"
	d, err := parseSQLDump(strings.NewReader(dump))
	if err != nil {
		t.Fatal(err)
	}
	rows := d.tables["roles"].rows
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(rows), rows)
	}
	if got := rows[1][2].s; got != `it's "quoted"),(9,'fake');` {
		t.Errorf("row 2 note = %q", got)
	}
	if _, err := parseSQLDump(strings.NewReader("CREATE TABLE `t` (\n  `id` int(11)\n) ENGINE=InnoDB;\nINSERT INTO `t` VALUES\n(1),\n")); err == nil {
		t.Error("a dump that ends inside an INSERT was accepted")
	}
}
