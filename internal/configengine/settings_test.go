package configengine

import (
	"strings"
	"testing"

	"github.com/Easy5GCore/EasyOpen5GS/internal/cfgformat"
)

const plain = "S3cr3t-Pl41n-v4lue"

// noLeak fails when the plaintext appears in s.
func noLeak(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, plain) {
		t.Errorf("plaintext in %s: %s", what, s)
	}
}

func TestSettingsEditSecretValues(t *testing.T) {
	path := "/etc/redis/redis.conf"
	f := formatFor("redis", path)
	live := "port 6379\n"
	for _, bad := range []string{"", plain + " x", plain + "\"", plain + "\n", "a«secret:b»"} {
		_, _, err := settingsEdit("redis", path, f, live, live, []cfgformat.Change{
			{Key: "redis:requirepass", Value: bad, Enabled: true, Create: true, Secret: true}})
		if err == nil {
			t.Errorf("value %q accepted", bad)
			continue
		}
		if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("error repeats the value: %v", err)
		}
	}
	// Per format: spaces are fine in YAML, not in INI; $ not in env files.
	if err := secretValueProblem("yaml", "a b"); err != nil {
		t.Error(err)
	}
	for format, v := range map[string]string{"ini": "a#b", "redis": "a\tb", "env": "a$b"} {
		if secretValueProblem(format, v) == nil {
			t.Errorf("%s accepted %q", format, v)
		}
	}
}

func TestSettingsEditMasksTypedSecrets(t *testing.T) {
	// A password typed into an ordinary field becomes a secret too; the
	// name avoids the ones the live file uses.
	path := "/etc/grafana/grafana.ini"
	f := formatFor("grafana", path)
	live := "[security]\nadmin_user = admin\nadmin_password = «secret:grafana.grafana.admin_password»\n"
	out, secrets, err := settingsEdit("grafana", path, f, live, live, []cfgformat.Change{
		{Key: "ini:security.admin_password", Value: plain, Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	noLeak(t, "draft", out)
	if !strings.Contains(out, "admin_password = «secret:grafana.grafana.admin_password.2»") || secrets["grafana.grafana.admin_password.2"] != plain {
		t.Errorf("draft:\n%s", out)
	}
	// The grafana.ini catalog marks database.password a secret: the form
	// adds it from a password field, never from a plain one.
	if _, _, err := settingsEdit("grafana", path, f, live, live, []cfgformat.Change{
		{Key: "ini:database.password", Create: true, Kind: "ini", Section: "database", Name: "password", Value: plain, Enabled: true}}); err == nil {
		t.Error("a catalog secret added from a plain field was accepted")
	} else if strings.Contains(err.Error(), plain) {
		t.Errorf("error repeats the value: %v", err)
	}
	out, secrets, err = settingsEdit("grafana", path, f, live, live, []cfgformat.Change{
		{Key: "ini:database.password", Create: true, Kind: "ini", Section: "database", Name: "password", Value: plain, Enabled: true, Secret: true}})
	if err != nil {
		t.Fatal(err)
	}
	noLeak(t, "draft", out)
	if len(secrets) != 1 {
		t.Errorf("secrets = %v", keys(secrets))
	}
}

func TestMaskAdditions(t *testing.T) {
	in := strings.Join([]string{
		"masterauth " + plain,
		"tls-key-file-pass " + plain + "2",
		"mysql-pass = " + plain + "3",
		`modparam("auth", "secret", "` + plain + `4")`,
		`modparam("auth_db", "password_column", "password")`,
		"export API_TOKEN=" + plain + "5",
		"bypass = notasecret",
		"",
	}, "\n")
	out, found := Mask("x", "/etc/x/x.conf", in)
	noLeak(t, "masked", out)
	if len(found) != 5 {
		t.Errorf("found %v", keys(found))
	}
	if !strings.Contains(out, `modparam("auth_db", "password_column", "password")`) || !strings.Contains(out, "bypass = notasecret") {
		t.Errorf("masked too much:\n%s", out)
	}
	// The same key with two values: two names.
	out, found = Mask("hss", "/etc/open5gs-hss/config.yaml", "database:\n  password: a1\ninfluxdb:\n  password: b2\nredis:\n  password: a1\n")
	if len(found) != 2 || found["hss.config.password"] != "a1" || found["hss.config.password.2"] != "b2" {
		t.Errorf("found %v", found)
	}
	if strings.Count(out, "«secret:hss.config.password»") != 2 || strings.Count(out, "«secret:hss.config.password.2»") != 1 {
		t.Errorf("masked:\n%s", out)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSettingsEditRemoveListEntry(t *testing.T) {
	path := "/etc/open5gs/upf.yaml"
	f := formatFor("upf", path)
	live := "upf:\n  session:\n    - subnet: 192.0.2.0/24\n      dnn: internet\n    - subnet: 198.51.100.0/24\n      dnn: ims\n"
	// the first entry goes: the second moves up, nothing else is "lost"
	out, _, err := settingsEdit("upf", path, f, live, live, []cfgformat.Change{
		{Key: "yaml:upf.session[0]", Kind: cfgformat.KindRemoveEntry}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "internet") || !strings.Contains(out, "dnn: ims") {
		t.Fatalf("wrong entry removed:\n%s", out)
	}
}
