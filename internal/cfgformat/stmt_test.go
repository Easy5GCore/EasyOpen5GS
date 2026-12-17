package cfgformat

import (
	"strings"
	"testing"
)

const fdSample = `# This is a sample configuration file for freeDiameter daemon.
Identity = "mme.localdomain";
Realm = "localdomain";

# Port = 3868;
#No_SCTP;
No_TCP;
ListenOn = "127.0.0.2";
# Load the dictionaries.
LoadExtension = "dbg_msg_dumps.fdx" : "0x8888";
LoadExtension = "dict_rfc5777.fdx";

ConnectPeer = "hss.localdomain" { ConnectTo = "127.0.0.8"; No_TLS; };
ConnectPeer = "pcrf.localdomain" {
	ConnectTo = "127.0.0.4";
	No_TLS;
};
`

func TestFreeDiameterParse(t *testing.T) {
	st, err := FreeDiameter{}.Parse(fdSample)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Setting{}
	for _, s := range st {
		got[s.Key] = s
	}
	want := map[string]struct {
		val, typ string
		on       bool
	}{
		"fd:Identity":        {"mme.localdomain", TypeString, true},
		"fd:Port":            {"3868", TypeInt, false},
		"fd:No_SCTP":         {"", TypeFlag, false},
		"fd:No_TCP":          {"", TypeFlag, true},
		"fd:LoadExtension":   {`"dbg_msg_dumps.fdx" : "0x8888"`, TypeString, true},
		"fd:LoadExtension#1": {"dict_rfc5777.fdx", TypeString, true},
		"fd:ConnectPeer":     {`"hss.localdomain" { ConnectTo = "127.0.0.8"; No_TLS; }`, TypeString, true},
		"fd:ConnectPeer#1":   {"", "", true},
		"fd:ListenOn":        {"127.0.0.2", TypeString, true},
		"fd:Realm":           {"localdomain", TypeString, true},
	}
	for k, w := range want {
		s, ok := got[k]
		if !ok {
			t.Errorf("%s missing (have %v)", k, st)
			continue
		}
		if w.typ != "" && (s.Value != w.val || s.Type != w.typ) || s.Enabled != w.on {
			t.Errorf("%s = %q %s %v, want %q %s %v", k, s.Value, s.Type, s.Enabled, w.val, w.typ, w.on)
		}
	}
	if got["fd:ConnectPeer#1"].NoToggle == "" {
		t.Error("multi-line ConnectPeer should not be toggleable")
	}
	if _, ok := got["fd:This"]; ok {
		t.Error("prose comment parsed as a setting")
	}
}

func TestFreeDiameterApply(t *testing.T) {
	out, err := FreeDiameter{}.Apply(fdSample, []Change{
		{Key: "fd:Identity", Value: "mme.epc.mnc001.mcc001.3gppnetwork.org", Enabled: true},
		{Key: "fd:Port", Value: "3870", Enabled: true},
		{Key: "fd:No_SCTP", Enabled: true},
		{Key: "fd:No_TCP", Enabled: false},
		{Key: "fd:TcTimer", Value: "10", Enabled: true, Create: true, Type: TypeInt},
		{Key: "fd:TLS_Cred", Value: `"/a.pem", "/a.key"`, Enabled: true, Create: true, Type: TypeString},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{`Identity = "mme.epc.mnc001.mcc001.3gppnetwork.org";`, "\nPort = 3870;", "\nNo_SCTP;", "\n#No_TCP;", "\nTcTimer = 10;\n", `TLS_Cred = "/a.pem", "/a.key";`} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
	if _, err := (FreeDiameter{}).Apply(fdSample, []Change{{Key: "fd:ConnectPeer#1", Enabled: false}}); err == nil {
		t.Error("switching off a multi-line statement should fail")
	}
}

const namedConf = `// named.conf.options
options {
	directory "/var/cache/bind";
	// recursion no;
	listen-on { 10.0.0.1; };
	listen-on-v6 { ::1; fe80::1; };
	allow-query { any; }; /* everyone */
	dnssec-validation auto;
};

zone "5gc.mnc001.mcc001.3gppnetwork.org" {
	type primary;
	file "/etc/bind/db.5gc";
};
zone "epc.mnc001.mcc001.3gppnetwork.org" { type primary; file "/etc/bind/db.epc"; };
include "/etc/bind/named.conf.local";
`

func TestBindParseApply(t *testing.T) {
	b := Bind{Known: func(k string) bool { return k == "bind:options.recursion" }}
	st, err := b.Parse(namedConf)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Setting{}
	for _, s := range st {
		got[s.Key] = s
	}
	for k, v := range map[string]string{
		"bind:options.directory": "/var/cache/bind", "bind:options.listen-on": "{ 10.0.0.1; }",
		"bind:options.recursion": "no", "bind:zone.type": "primary", "bind:zone.file#1": "/etc/bind/db.epc",
		"bind:include": "/etc/bind/named.conf.local",
	} {
		if got[k].Value != v {
			t.Errorf("%s = %q, want %q", k, got[k].Value, v)
		}
	}
	if got["bind:options.recursion"].Enabled || !got["bind:options.directory"].Enabled {
		t.Error("enabled states wrong")
	}
	if got["bind:zone.file"].Section != `zone "5gc.mnc001.mcc001.3gppnetwork.org"` {
		t.Errorf("zone section = %q", got["bind:zone.file"].Section)
	}
	out, err := b.Apply(namedConf, []Change{
		{Key: "bind:options.recursion", Value: "yes", Enabled: true},
		{Key: "bind:options.dnssec-validation", Value: "no", Enabled: true},
		{Key: "bind:zone.file#1", Value: "/etc/bind/db.epc2", Enabled: true},
		{Key: "bind:options.max-cache-size", Value: "64m", Enabled: true, Create: true},
		{Key: "bind:options.directory", Value: "/var/cache/bind", Enabled: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"\trecursion yes;", "\tdnssec-validation no;", `file "/etc/bind/db.epc2";`, "\tmax-cache-size 64m;\n};", `	// directory "/var/cache/bind";`} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
}

const chronyConf = `# Welcome to the chrony configuration file.
confdir /etc/chrony/conf.d
pool 2.debian.pool.ntp.org iburst
#server ntp.example.org iburst
sourcedir /etc/chrony/sources.d
keyfile /etc/chrony/chrony.keys
driftfile /var/lib/chrony/chrony.drift
#log tracking measurements statistics
# Use time sources from DHCP.
rtcsync
makestep 1 3
`

func TestChronyParseApply(t *testing.T) {
	st, err := Chrony{}.Parse(chronyConf)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Setting{}
	for _, s := range st {
		got[s.Key] = s
	}
	if got["chrony:pool"].Value != "2.debian.pool.ntp.org iburst" || got["chrony:server"].Enabled || got["chrony:rtcsync"].Type != TypeFlag ||
		got["chrony:log"].Value != "tracking measurements statistics" {
		t.Errorf("parse: %+v", st)
	}
	if _, ok := got["chrony:use"]; ok {
		t.Error("prose comment parsed")
	}
	out, err := Chrony{}.Apply(chronyConf, []Change{
		{Key: "chrony:server", Value: "10.0.0.1 iburst", Enabled: true},
		{Key: "chrony:makestep", Value: "1 -1", Enabled: true},
		{Key: "chrony:rtcsync", Enabled: false},
		{Key: "chrony:pool#1", Value: "pool.ntp.org iburst", Enabled: true, Create: true},
		{Key: "chrony:allow", Value: "10.0.0.0/8", Enabled: true, Create: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"\nserver 10.0.0.1 iburst\n", "\nmakestep 1 -1\n", "\n#rtcsync\n", "pool 2.debian.pool.ntp.org iburst\npool pool.ntp.org iburst\n", "\nallow 10.0.0.0/8\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
}
