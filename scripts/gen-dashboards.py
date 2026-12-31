#!/usr/bin/env python3
"""Generates the EasyOpen5GS Grafana dashboards.

The JSON in internal/observability/dashboards is committed and embedded in
easyopen5gs-api; `make dist` ships it and packaging/observability installs it.
Edit this script and run it to change the dashboards:

    python3 scripts/gen-dashboards.py internal/observability/dashboards

Then run go test ./internal/observability/: every metric a query uses must be
listed in internal/observability/testdata/metrics.txt, and every panel needs
a description.

Metric names come from the sources, never from guesswork:
  - Open5GS v2.8.0 src/{amf,smf,upf,mme,pcf,hss,pcrf}/metrics.c, checked
    against what the code actually updates. Some metrics are declared but
    never change, and are left out on purpose: the UPF's N3 packet and
    volume counters (compiled out with #if 0 in upf/gtp-path.c, issue #2210),
    the AMF's registration-time histogram (never observed), the SMF's
    n4sessionestabreq and gtp_new_node_failed (never incremented). User-plane
    throughput comes from the host's interface counters (ogstun, N3/S1-U)
    instead.
  - The exporters' own /metrics on the installed Ubuntu versions (node 1.10.2,
    BIND 0.8.0, FRR 1.10.0, Prometheus 2.53.5) and easyopen5gs-api's MongoDB
    collector (internal/observability/mongo.go).
"""
import json
import re
import sys

OUT = sys.argv[1]
DS = {"type": "prometheus", "uid": "easyopen5gs-prometheus"}
RI = "$__rate_interval"

# The web UI's palette (web/src/index.css, dark theme), so the dashboards
# read as part of the app in both themes.
C = {
    "accent": "#4f8cff",  # requests, uplink, primary series
    "ok": "#22c55e",      # success, running
    "warn": "#f59e0b",    # rejects, degraded
    "err": "#ef4444",     # failures, down
    "info": "#06b6d4",    # downlink, secondary series
    "violet": "#a78bfa",  # tertiary series
    "muted": "#8a94a6",   # limits, idle
}

# Interfaces that never carry core traffic.
NETX = 'device!~"lo|veth.*|docker.*|br-.*"'
FSX = 'fstype!~"tmpfs|ramfs|squashfs|overlay"'


def colors(mapping):
    """Overrides pinning series (by legend) to palette colours."""
    return [{"matcher": {"id": "byName", "options": k},
             "properties": [{"id": "color", "value": {"mode": "fixed", "fixedColor": C[v]}}]}
            for k, v in mapping.items()]


# Open5GS counters as Prometheus stores them: the open5gs scrape job appends
# _total to every name this matches (Open5GSCounterPattern in
# internal/observability/observability.go; keep the two the same). Queries
# below use the names Open5GS exposes; _targets adds the suffix.
O5GS_COUNTER = r"fivegs_(?:amf|smf|upf|pcf|nrf|bsf|ausf|udm|udr|nssf)function_\w+(?:req|succ|fail|reject|update|report)|fivegs_(?:nrf|scp|bsf)function_(?:nfregistrations|nfderegistrations|requestsreceived|requestsforwarded|discoveriessent|errors|binding_registrations|binding_deregistrations|discovery_notfound)|fivegs_udrfunction_db_notfound|sgwc_s11_create_session_(?:requests|failures)|fivegs_ep_n3_gtp_[a-z0-9]+|(?:s6a|cx|swx|gx|rx)_(?:rx|tx)_[a-z]+(?:_error)?|(?:gtp_node_)?(?:s5c|gn)_rx_(?:[a-z]+|parse_failed)|gtp_new_node_failed|(?:easycore|globex5gs)_(?:sgwu_relay|upf_native)_[a-z_]+"


def o5gs_total(expr):
    return re.sub(rf"(?<![\w:])({O5GS_COUNTER})(?![\w:])", r"\g<0>_total", expr)


class Board:
    def __init__(self, uid, title, description, tags):
        self.d = {
            "uid": uid, "title": title, "description": description,
            "tags": ["easyopen5gs"] + tags, "timezone": "browser", "editable": False,
            "graphTooltip": 1, "schemaVersion": 39, "version": 1,
            "time": {"from": "now-6h", "to": "now"}, "refresh": "30s",
            "fiscalYearStartMonth": 0, "liveNow": False,
            "annotations": {"list": []},
            "links": [{"title": "EasyOpen5GS dashboards", "type": "dashboards", "tags": ["easyopen5gs"],
                       "asDropdown": True, "includeVars": False, "keepTime": True,
                       "targetBlank": False, "icon": "external link", "tooltip": "", "url": ""}],
            "templating": {"list": []}, "panels": [],
        }
        self.id = 0
        self.x = 0
        self.y = 0
        self.rowh = 0

    def link(self, title, uid):
        """A link in the dashboard's header to another provisioned dashboard."""
        self.d["links"].append({"title": title, "type": "link", "url": f"/grafana/d/{uid}", "icon": "dashboard",
                                "asDropdown": False, "includeVars": False, "keepTime": True, "targetBlank": False,
                                "tooltip": "", "tags": []})

    def instance_var(self, nf):
        """A node picker: an HA pair runs each function on both nodes."""
        self.d["templating"]["list"].append({
            "name": "instance", "label": "Node", "type": "query", "datasource": DS,
            "query": {"query": f'label_values(up{{job="open5gs",nf="{nf}"}}, instance)', "refId": "instance"},
            "definition": f'label_values(up{{job="open5gs",nf="{nf}"}}, instance)',
            "refresh": 2, "sort": 1, "multi": True, "includeAll": True, "allValue": ".*",
            "current": {"selected": True, "text": "All", "value": "$__all"}, "hide": 0, "options": []})

    def _place(self, w, h):
        if self.x + w > 24:
            self.y += self.rowh
            self.x, self.rowh = 0, 0
        pos = {"h": h, "w": w, "x": self.x, "y": self.y}
        self.x += w
        self.rowh = max(self.rowh, h)
        return pos

    def row(self, title):
        if self.x:
            self.y += self.rowh
        self.x, self.rowh = 0, 0
        self.id += 1
        self.d["panels"].append({"type": "row", "title": title, "collapsed": False, "id": self.id,
                                 "gridPos": {"h": 1, "w": 24, "x": 0, "y": self.y}, "panels": []})
        self.y += 1

    def _targets(self, targets, instant=False):
        out = []
        for i, t in enumerate(targets):
            expr, legend = t if isinstance(t, tuple) else (t, "")
            expr = o5gs_total(expr)
            out.append({"refId": chr(65 + i), "datasource": DS, "expr": expr, "legendFormat": legend or "__auto",
                        "range": not instant, "instant": instant, "editorMode": "code"})
        return out

    def ts(self, title, desc, targets, unit="short", w=12, h=8, stack=False, bars=False, minv=0, maxv=None,
           overrides=None, decimals=None, palette=None):
        self.id += 1
        custom = {"drawStyle": "bars" if bars else "line", "lineWidth": 2 if not bars else 1,
                  "fillOpacity": 80 if bars else 10, "gradientMode": "opacity", "showPoints": "never",
                  "spanNulls": False, "lineInterpolation": "smooth", "axisBorderShow": False,
                  "axisPlacement": "auto", "stacking": {"mode": "normal" if stack else "none", "group": "A"},
                  "thresholdsStyle": {"mode": "off"}}
        defaults = {"unit": unit, "custom": custom, "color": {"mode": "palette-classic"},
                    "thresholds": {"mode": "absolute", "steps": [{"color": C["ok"], "value": None}]}}
        if minv is not None:
            defaults["min"] = minv
        if maxv is not None:
            defaults["max"] = maxv
        if decimals is not None:
            defaults["decimals"] = decimals
        ov = list(overrides or [])
        if palette:
            ov = colors(palette) + ov
        self.d["panels"].append({
            "type": "timeseries", "title": title, "description": desc, "id": self.id, "datasource": DS,
            "gridPos": self._place(w, h),
            "fieldConfig": {"defaults": defaults, "overrides": ov},
            "options": {"legend": {"displayMode": "list", "placement": "bottom", "showLegend": True, "calcs": []},
                        "tooltip": {"mode": "multi", "sort": "desc"}},
            "targets": self._targets(targets),
        })

    # A stat panel's title is cut beyond about 45.5 * w - 99 pixels in a
    # 1440-pixel browser (Grafana keeps room for the info and menu icons):
    # 83 px at w=4, 174 at w=6, 265 at w=8. Stats are w=8 (three a row)
    # unless their titles are short; dashboards_test.go checks every title.
    def stat(self, title, desc, expr, unit="short", w=8, h=4, mappings=None, steps=None, color="value",
             graph=False, decimals=None, legend="", text="auto", sizes=None):
        self.id += 1
        defaults = {"unit": unit, "noValue": "no data", "mappings": mappings or [],
                    "color": {"mode": "thresholds"},
                    "thresholds": {"mode": "absolute", "steps": steps or [{"color": C["accent"], "value": None}]}}
        if decimals is not None:
            defaults["decimals"] = decimals
        targets = expr if isinstance(expr, list) else [(expr, legend)]
        self.d["panels"].append({
            "type": "stat", "title": title, "description": desc, "id": self.id, "datasource": DS,
            "gridPos": self._place(w, h),
            "fieldConfig": {"defaults": defaults, "overrides": []},
            "options": {"reduceOptions": {"calcs": ["lastNotNull"], "fields": "", "values": False},
                        "colorMode": color, "graphMode": "area" if graph else "none", "textMode": text,
                        "justifyMode": "auto", "orientation": "auto", "wideLayout": True,
                        "showPercentChange": False, **({"text": sizes} if sizes else {})},
            "targets": self._targets(targets, instant=not graph),
        })

    def bargauge(self, title, desc, targets, unit="short", w=12, h=8):
        self.id += 1
        self.d["panels"].append({
            "type": "bargauge", "title": title, "description": desc, "id": self.id, "datasource": DS,
            "gridPos": self._place(w, h),
            "fieldConfig": {"defaults": {"unit": unit, "noValue": "none", "min": 0,
                                         "color": {"mode": "fixed", "fixedColor": C["accent"]},
                                         "thresholds": {"mode": "absolute", "steps": [{"color": C["accent"], "value": None}]}},
                            "overrides": []},
            "options": {"reduceOptions": {"calcs": ["lastNotNull"], "fields": "", "values": False},
                        "orientation": "horizontal", "displayMode": "gradient", "showUnfilled": True,
                        "valueMode": "color", "namePlacement": "top", "sizing": "auto", "minVizHeight": 16,
                        "minVizWidth": 8, "maxVizHeight": 300},
            "targets": self._targets(targets, instant=True),
        })

    def save(self, name):
        with open(f"{OUT}/{name}", "w") as f:
            json.dump(self.d, f, indent=2, ensure_ascii=False)
            f.write("\n")


def vmap(options):
    """A value mapping: {value: (text, colour key)}."""
    return [{"type": "value", "options": {str(k): {"text": t, "color": C[c], "index": i}
                                          for i, (k, (t, c)) in enumerate(options.items())}}]


UPMAP = vmap({0: ("DOWN", "err"), 1: ("UP", "ok")})
UPSTEPS = [{"color": C["err"], "value": None}, {"color": C["ok"], "value": 1}]
# 2 * active + failed (see unit_state): running, failed, or stopped.
UNITMAP = vmap({2: ("running", "ok"), 1: ("FAILED", "err"), 0: ("stopped", "muted")})
UNITSTEPS = [{"color": C["muted"], "value": None}, {"color": C["err"], "value": 1}, {"color": C["ok"], "value": 2}]
COUNT = [{"color": C["accent"], "value": None}]


def up(b, title, sel, desc, w=8):
    b.stat(title, desc, f"max(up{{{sel}}})", mappings=UPMAP, steps=UPSTEPS, color="background", w=w)


def rate(m, by=""):
    grp = f" by ({by})" if by else ""
    return f"sum{grp}(rate({m}[{RI}]))"


def active_rate(m, by):
    """rate() by a label, keeping only the label values that changed in the
    dashboard's time range (an exporter that lists every possible value, such
    as all 24 DNS response codes, would otherwise fill the legend with zeros)."""
    return f"{rate(m, by)} and on ({by}) (sum by ({by}) (increase({m}[$__range])) > 0)"


def total(m, by=""):
    grp = f" by ({by})" if by else ""
    return f"sum{grp}({m})"


def inc1h(m):
    return f"sum(increase({m}[1h]))"


def unit_state(units_re, label="nf", strip="open5gs-(.+)d.service"):
    """One series per unit: 2 running, 1 failed, 0 stopped (node exporter's
    systemd collector)."""
    a = f'max by (name) (node_systemd_unit_state{{state="active",name=~"{units_re}"}})'
    f = f'max by (name) (node_systemd_unit_state{{state="failed",name=~"{units_re}"}})'
    return f'label_replace(2 * {a} + {f}, "{label}", "$1", "name", "{strip}")'


NF_UNITS = "open5gs-.+d.service"
OPEN5GS = 'job="open5gs"'


# ---------------------------------------------------------------- core overview
b = Board("eo5gs-overview", "Core overview",
          "The whole 4G/5G core at a glance: network functions, the RAN (eNodeBs, gNodeBs), connected UEs, sessions, "
          "attach and registration activity, authentication failures and user-plane traffic. Every figure comes from "
          "the Open5GS network functions' own metrics servers, the HSS's Diameter counters and the host's interface "
          "counters, scraped by the local Prometheus.",
          ["core", "overview"])
b.row("Network functions")
b.stat("Network functions", "Each Open5GS network function's systemd service: running, failed (crashed or could not "
       "start), or stopped (not used by this core type, or not deployed yet). From the node exporter's systemd collector.",
       [(unit_state(NF_UNITS), "{{nf}}")], mappings=UNITMAP, steps=UNITSTEPS, color="background", w=18, h=5)
b.stat("Metrics endpoints up", "Open5GS metrics servers Prometheus can read (AMF, SMF, UPF, PCF, MME, HSS, PCRF, as "
       "the core type runs them), of all it is told to read. The list follows the deployed plan.",
       [(f"count(up{{{OPEN5GS}}} == 1) or vector(0)", "up"), (f"count(up{{{OPEN5GS}}})", "configured")], w=6, h=5)
b.row("RAN")
b.stat("eNodeBs", "4G base stations with an S1 association to the MME (MME gauge enb).", total("enb"), w=8)
b.stat("gNodeBs", "5G base stations with an NG association to the AMF (AMF gauge gnb).", total("gnb"), w=8)
b.stat("4G UEs", "UEs with an S1 signalling connection through an eNodeB (MME gauge enb_ue). Idle UEs that released "
       "their connection are not counted.", total("enb_ue"), w=8)
b.stat("5G UEs", "UEs with an NG signalling connection through a gNodeB (AMF gauge ran_ue). Idle UEs that released "
       "their connection are not counted.", total("ran_ue"), w=8)
b.stat("5G registered", "Subscribers registered with the AMF, all slices (fivegs_amffunction_rm_registeredsubnbr, "
       "TS 28.552 RM.RegisteredSubNbr).", total("fivegs_amffunction_rm_registeredsubnbr"), w=8)
b.stat("4G attached (HSS)", "IMSIs the HSS holds a location for (hss_imsi): subscribers attached through this core's MME.",
       total("hss_imsi"), w=8)
b.ts("RAN nodes", "Base stations connected to the MME (eNodeBs) and the AMF (gNodeBs).", [
    (total("enb"), "eNodeBs"), (total("gnb"), "gNodeBs"),
], w=8, palette={"eNodeBs": "accent", "gNodeBs": "info"})
b.ts("Connected UEs", "UEs with a signalling connection through the RAN (4G: MME enb_ue, 5G: AMF ran_ue), and "
     "5G subscribers registered with the AMF.", [
    (total("enb_ue"), "4G UEs"), (total("ran_ue"), "5G UEs"),
    (total("fivegs_amffunction_rm_registeredsubnbr"), "5G registered"),
], w=8, palette={"4G UEs": "accent", "5G UEs": "info", "5G registered": "violet"})
b.ts("UE contexts", "UE contexts the MME and the AMF hold (mme_session, amf_session): one per attached or "
     "registered UE, connected or idle.", [
    (total("mme_session"), "MME"), (total("amf_session"), "AMF"),
], w=8, palette={"MME": "accent", "AMF": "info"})
b.row("Sessions")
b.stat("PDU sessions (5G)", "PDU sessions at the SMF, all slices (fivegs_smffunction_sm_sessionnbr).",
       total("fivegs_smffunction_sm_sessionnbr"), w=8)
b.stat("PDN sessions (4G)", "GTPv2 sessions the SMF (as PGW-C) holds on S5-C/S11 (gtp2_sessions_active).",
       total("gtp2_sessions_active"), w=8)
b.stat("Bearers", "Bearers the SMF holds (bearers_active): default and dedicated, 4G and 5G.",
       total("bearers_active"), w=8)
b.stat("UEs with sessions", "UEs the SMF holds at least one session for (ues_active).", total("ues_active"), w=8)
b.stat("UPF sessions", "Sessions the UPF forwards traffic for (fivegs_upffunction_upf_sessionnbr). It should match "
       "the SMF's PFCP sessions.", total("fivegs_upffunction_upf_sessionnbr"), w=8)
b.stat("PFCP associations", "SMF to UPF PFCP associations, as the SMF sees them (pfcp_peers_active, nf=smf).",
       f'sum(pfcp_peers_active{{nf="smf"}})', w=8)
b.ts("Sessions", "Sessions over time: 5G PDU sessions, 4G GTPv2 sessions, bearers and the UPF's sessions.", [
    (total("fivegs_smffunction_sm_sessionnbr"), "PDU sessions (5G)"),
    (total("gtp2_sessions_active"), "PDN sessions (4G)"),
    (total("bearers_active"), "bearers"),
    (total("fivegs_upffunction_upf_sessionnbr"), "UPF sessions"),
], w=24, palette={"PDU sessions (5G)": "info", "PDN sessions (4G)": "accent", "bearers": "violet", "UPF sessions": "ok"})
b.row("Attach, registration and session activity")
b.ts("5G registrations", "Initial registrations requested and completed at the AMF, and failures (all causes). "
     "Mobility and periodic updates are on the 5GC dashboard.", [
    (rate("fivegs_amffunction_rm_reginitreq"), "requested"),
    (rate("fivegs_amffunction_rm_reginitsucc"), "completed"),
    (rate("fivegs_amffunction_rm_reginitfail"), "failed"),
], unit="reqps", w=8, palette={"requested": "accent", "completed": "ok", "failed": "err"})
b.ts("4G attaches (HSS)", "Update Location Requests the HSS received from the MME (S6a ULR): one per attach, and per "
     "tracking area update to a new MME. Errors are ULRs the HSS answered with a failure (unknown subscriber, roaming "
     "not allowed...). The MME has no attach counter of its own.", [
    (rate("s6a_rx_ulr"), "attaches (ULR)"), (rate("s6a_rx_ulr_error"), "rejected"),
], unit="reqps", w=8, palette={"attaches (ULR)": "accent", "rejected": "err"})
b.ts("Session setup", "5G PDU session establishments requested, completed and failed at the SMF, and 4G Create "
     "Session Requests the SMF (PGW-C) received on S5-C.", [
    (rate("fivegs_smffunction_sm_pdusessioncreationreq"), "5G requested"),
    (rate("fivegs_smffunction_sm_pdusessioncreationsucc"), "5G completed"),
    (rate("fivegs_smffunction_sm_pdusessioncreationfail"), "5G failed"),
    (rate("s5c_rx_createsession"), "4G create session"),
], unit="reqps", w=8, palette={"5G requested": "info", "5G completed": "ok", "5G failed": "err", "4G create session": "accent"})
b.stat("5G registration success (1 h)", "Initial registrations completed divided by those requested at the AMF over "
       "the last hour. No data when nothing registered.",
       f'{inc1h("fivegs_amffunction_rm_reginitsucc")} / {inc1h("fivegs_amffunction_rm_reginitreq")}',
       unit="percentunit", decimals=1, w=8,
       steps=[{"color": C["err"], "value": None}, {"color": C["warn"], "value": 0.8}, {"color": C["ok"], "value": 0.95}])
b.stat("4G attach success (1 h)", "Update Location Requests the HSS answered successfully over the last hour, of all it "
       "received. No data when nothing attached.",
       f'1 - {inc1h("s6a_rx_ulr_error")} / {inc1h("s6a_rx_ulr")}',
       unit="percentunit", decimals=1, w=8,
       steps=[{"color": C["err"], "value": None}, {"color": C["warn"], "value": 0.8}, {"color": C["ok"], "value": 0.95}])
b.stat("Auth failures (1 h)", "Authentication failures over the last hour. 5G: authentication rejects the AMF sent "
       "and authentication failures UEs reported (MAC or synch failure). 4G: Authentication Information Requests "
       "(S6a AIR) the HSS answered with an error (unknown IMSIs, missing keys).",
       [(f'{inc1h("fivegs_amffunction_amf_authreject")} + ({inc1h("fivegs_amffunction_amf_authfail")} or vector(0))', "5G"),
        (inc1h("s6a_rx_air_error"), "4G")],
       w=8, steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}, {"color": C["err"], "value": 10}])
b.ts("Authentication", "Authentication requests the AMF sent, rejects it sent and failures UEs reported (5G); "
     "Authentication Information Requests the HSS received and those it answered with an error (4G).", [
    (rate("fivegs_amffunction_amf_authreq"), "5G requests"),
    (rate("fivegs_amffunction_amf_authreject"), "5G rejects"),
    (rate("fivegs_amffunction_amf_authfail"), "5G UE failures"),
    (rate("s6a_rx_air"), "4G AIR"),
    (rate("s6a_rx_air_error"), "4G AIR errors"),
], unit="reqps", w=12, palette={"5G requests": "info", "5G rejects": "warn", "5G UE failures": "err",
                                "4G AIR": "accent", "4G AIR errors": "violet"})
b.ts("Registration failures by cause", "Initial registration failures at the AMF by 5GMM cause (TS 24.501 9.11.3.2), "
     "e.g. 3 illegal UE, 7 5GS services not allowed, 11 PLMN not allowed, 62 no network slices available.", [
    (rate("fivegs_amffunction_rm_reginitfail", "cause"), "cause {{cause}}"),
], unit="reqps", w=12, stack=True, bars=True)
b.row("User plane")
b.ts("UE traffic (ogstun)", "Traffic to and from the UEs, measured on the UPF's TUN device ogstun: uplink is what UEs "
     "send (decapsulated from GTP-U), downlink what they receive. Bits per second.", [
    (f'sum(rate(node_network_receive_bytes_total{{device="ogstun"}}[{RI}])) * 8', "uplink"),
    (f'sum(rate(node_network_transmit_bytes_total{{device="ogstun"}}[{RI}])) * 8', "downlink"),
], unit="bps", w=12, palette={"uplink": "accent", "downlink": "info"})
b.ts("UE packets (ogstun)", "Packets per second to and from the UEs on ogstun, and packets the kernel dropped there.", [
    (f'sum(rate(node_network_receive_packets_total{{device="ogstun"}}[{RI}]))', "uplink"),
    (f'sum(rate(node_network_transmit_packets_total{{device="ogstun"}}[{RI}]))', "downlink"),
    (f'sum(rate(node_network_receive_drop_total{{device="ogstun"}}[{RI}])) + sum(rate(node_network_transmit_drop_total{{device="ogstun"}}[{RI}]))', "dropped"),
], unit="pps", w=12, palette={"uplink": "accent", "downlink": "info", "dropped": "err"})
b.save("10-core-overview.json")


# The per-function boards (see the end of this file), linked from the 5GC and EPC boards.
NF5GC_BOARDS = [("eo5gs-nrf", "NRF"), ("eo5gs-scp", "SCP"), ("eo5gs-ausf", "AUSF"), ("eo5gs-udm", "UDM"),
                ("eo5gs-udr", "UDR"), ("eo5gs-nssf", "NSSF"), ("eo5gs-bsf", "BSF")]
NFEPC_BOARDS = [("eo5gs-sgwc", "SGW-C"), ("eo5gs-sgwu", "SGW-U")]

# ---------------------------------------------------------------- 5GC
b = Board("eo5gs-5gc", "5GC: AMF, SMF, PCF and the SBI functions",
          "The 5G core's control plane in detail: the AMF's registrations, authentication, paging and configuration "
          "updates; the SMF's PDU sessions, QoS flows and N4 (PFCP); the PCF's policy associations. From each "
          "function's own metrics server (Open5GS v2.8 metrics.c); the NRF, SCP, AUSF, UDM, UDR, NSSF and BSF "
          "export theirs from the EasyCore-gOpen5GS fork.",
          ["core", "5gc", "amf", "smf", "pcf", "nrf", "scp", "ausf", "udm", "udr", "nssf", "bsf"])
b.row("AMF")
up(b, "AMF metrics", f'{OPEN5GS},nf="amf"', "Prometheus can read the AMF's metrics server.")
b.stat("gNodeBs", "gNodeBs with an NG association (gnb).", total("gnb"))
b.stat("UEs on the RAN", "UEs with an NG signalling connection (ran_ue).", total("ran_ue"))
b.stat("UE contexts", "UE contexts the AMF holds, connected or idle (amf_session).", total("amf_session"))
b.stat("Registered", "Registered subscribers, all slices (fivegs_amffunction_rm_registeredsubnbr).",
       total("fivegs_amffunction_rm_registeredsubnbr"))
b.stat("Registrations (1 h)", "Initial registrations completed in the last hour.",
       inc1h("fivegs_amffunction_rm_reginitsucc"))
b.ts("Registrations by type", "Registration requests at the AMF by type (TS 28.552 RM.RegInit/RegMob/RegPeriod/"
     "RegEmerg): initial, mobility update, periodic update, emergency.", [
    (rate("fivegs_amffunction_rm_reginitreq"), "initial"),
    (rate("fivegs_amffunction_rm_regmobreq"), "mobility"),
    (rate("fivegs_amffunction_rm_regperiodreq"), "periodic"),
    (rate("fivegs_amffunction_rm_regemergreq"), "emergency"),
], unit="reqps", w=8, palette={"initial": "accent", "mobility": "info", "periodic": "violet", "emergency": "err"})
b.ts("Registrations completed", "Registrations the AMF completed, by type.", [
    (rate("fivegs_amffunction_rm_reginitsucc"), "initial"),
    (rate("fivegs_amffunction_rm_regmobsucc"), "mobility"),
    (rate("fivegs_amffunction_rm_regperiodsucc"), "periodic"),
    (rate("fivegs_amffunction_rm_regemergsucc"), "emergency"),
], unit="reqps", w=8, palette={"initial": "ok", "mobility": "info", "periodic": "violet", "emergency": "err"})
b.ts("Registration failures by cause", "Registrations the AMF rejected, by type and 5GMM cause (TS 24.501 9.11.3.2).", [
    (rate("fivegs_amffunction_rm_reginitfail", "cause"), "initial, cause {{cause}}"),
    (rate("fivegs_amffunction_rm_regmobfail", "cause"), "mobility, cause {{cause}}"),
    (rate("fivegs_amffunction_rm_regperiodfail", "cause"), "periodic, cause {{cause}}"),
    (rate("fivegs_amffunction_rm_regemergfail", "cause"), "emergency, cause {{cause}}"),
], unit="reqps", w=8, stack=True, bars=True)
b.ts("Authentication", "Authentication requests the AMF sent, rejects it sent (the UE's response was wrong) and "
     "failures UEs reported, by cause (20 MAC failure, 21 synch failure, 26 non-5G authentication unacceptable).", [
    (rate("fivegs_amffunction_amf_authreq"), "requests"),
    (rate("fivegs_amffunction_amf_authreject"), "rejects"),
    (rate("fivegs_amffunction_amf_authfail", "cause"), "UE failure, cause {{cause}}"),
], unit="reqps", w=8, palette={"requests": "accent", "rejects": "err"})
b.ts("Paging", "Paging the AMF started for idle UEs with downlink data or signalling, and pagings the UE answered.", [
    (rate("fivegs_amffunction_mm_paging5greq"), "paging"),
    (rate("fivegs_amffunction_mm_paging5gsucc"), "answered"),
], unit="reqps", w=8, palette={"paging": "accent", "answered": "ok"})
b.ts("Configuration updates", "UE Configuration Update commands the AMF sent (new GUTI, slices, time zone) and those "
     "the UE completed.", [
    (rate("fivegs_amffunction_mm_confupdate"), "sent"),
    (rate("fivegs_amffunction_mm_confupdatesucc"), "completed"),
], unit="reqps", w=8, palette={"sent": "accent", "completed": "ok"})
b.bargauge("Registered by slice", "Registered subscribers per PLMN and S-NSSAI (slice/service type and differentiator).",
           [("sum by (plmnid, snssai) (fivegs_amffunction_rm_registeredsubnbr)", "PLMN {{plmnid}} slice {{snssai}}")],
           w=24, h=6)
b.row("SMF")
up(b, "SMF metrics", f'{OPEN5GS},nf="smf"', "Prometheus can read the SMF's metrics server.")
b.stat("PDU sessions", "PDU sessions, all slices (fivegs_smffunction_sm_sessionnbr).", total("fivegs_smffunction_sm_sessionnbr"))
b.stat("QoS flows", "QoS flows across every PDU session (fivegs_smffunction_sm_qos_flow_nbr).",
       total("fivegs_smffunction_sm_qos_flow_nbr"))
b.stat("UEs with sessions", "UEs with at least one session (ues_active).", total("ues_active"))
b.stat("PFCP associations", "UPFs the SMF has a PFCP association with (pfcp_peers_active).", 'sum(pfcp_peers_active{nf="smf"})')
b.stat("PFCP sessions", "PFCP sessions the SMF holds with its UPFs (pfcp_sessions_active).", total("pfcp_sessions_active"))
b.ts("PDU session establishment", "PDU session establishments requested, completed and failed at the SMF, all slices.", [
    (rate("fivegs_smffunction_sm_pdusessioncreationreq"), "requested"),
    (rate("fivegs_smffunction_sm_pdusessioncreationsucc"), "completed"),
    (rate("fivegs_smffunction_sm_pdusessioncreationfail"), "failed"),
], unit="reqps", w=8, palette={"requested": "accent", "completed": "ok", "failed": "err"})
b.ts("PDU session failures by cause", "PDU session establishments the SMF rejected, by 5GSM cause (TS 24.501 9.11.4.2), "
     "e.g. 27 missing or unknown DNN, 29 user authentication failed, 33 requested service option not subscribed.", [
    (rate("fivegs_smffunction_sm_pdusessioncreationfail", "cause"), "cause {{cause}}"),
], unit="reqps", w=8, stack=True, bars=True)
b.ts("N4 (PFCP) to the UPF", "N4 session establishments that failed (by cause), and session reports the UPF sent and "
     "the SMF handled (usage reports, downlink data notifications).", [
    (rate("fivegs_smffunction_sm_n4sessionestabfail", "cause"), "establishment failed, cause {{cause}}"),
    (rate("fivegs_smffunction_sm_n4sessionreport"), "reports"),
    (rate("fivegs_smffunction_sm_n4sessionreportsucc"), "reports handled"),
], unit="reqps", w=8, palette={"reports": "accent", "reports handled": "ok"})
b.ts("Sessions by slice", "PDU sessions per PLMN and S-NSSAI.", [
    ("sum by (plmnid, snssai) (fivegs_smffunction_sm_sessionnbr)", "{{plmnid}} {{snssai}}"),
], w=12)
b.ts("QoS flows by 5QI", "QoS flows per 5QI (TS 23.501 table 5.7.4-1: 9 default internet, 5 IMS signalling, 1 voice).", [
    ("sum by (fiveqi) (fivegs_smffunction_sm_qos_flow_nbr)", "5QI {{fiveqi}}"),
], w=12)
b.row("PCF")
up(b, "PCF metrics", f'{OPEN5GS},nf="pcf"', "Prometheus can read the PCF's metrics server.", w=6)
b.stat("Policy sessions", "SM policy associations the PCF holds, all slices (fivegs_pcffunction_pa_sessionnbr).",
       total("fivegs_pcffunction_pa_sessionnbr"), w=6)
b.ts("Policy associations", "AM (access and mobility, from the AMF) and SM (session, from the SMF) policy association "
     "requests the PCF received and completed.", [
    (rate("fivegs_pcffunction_pa_policyamassoreq"), "AM requested"),
    (rate("fivegs_pcffunction_pa_policyamassosucc"), "AM completed"),
    (rate("fivegs_pcffunction_pa_policysmassoreq"), "SM requested"),
    (rate("fivegs_pcffunction_pa_policysmassosucc"), "SM completed"),
], unit="reqps", w=12, palette={"AM requested": "accent", "AM completed": "ok", "SM requested": "info", "SM completed": "violet"})
# The SBI-only functions (EasyCore-gOpen5GS fork metrics servers; names from src/<nf>/metrics.c).
b.row("NRF and SCP")
up(b, "NRF metrics", f'{OPEN5GS},nf="nrf"', "Prometheus can read the NRF's metrics server.", w=6)
b.stat("NF instances", "NF instances registered at the NRF right now (fivegs_nrffunction_nf_instances).",
       total("fivegs_nrffunction_nf_instances"), w=6)
up(b, "SCP metrics", f'{OPEN5GS},nf="scp"', "Prometheus can read the SCP's metrics server.", w=6)
b.stat("SCP errors (1 h)", "Requests the SCP could not route or forward in the last hour (fivegs_scpfunction_errors).",
       inc1h("fivegs_scpfunction_errors"), w=6, steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.ts("NRF registrations and discovery", "NF registrations and deregistrations, discovery requests and subscription "
     "requests and cancellations the NRF handled, per second.", [
    (rate("fivegs_nrffunction_nfregistrations"), "registrations"),
    (rate("fivegs_nrffunction_nfderegistrations"), "deregistrations"),
    (rate("fivegs_nrffunction_nfdiscoveryreq"), "discovery"),
    (rate("fivegs_nrffunction_nfsubscriptionreq"), "subscribe"),
    (rate("fivegs_nrffunction_nfunsubscriptionreq"), "unsubscribe"),
], unit="reqps", w=12, palette={"registrations": "ok", "deregistrations": "warn", "discovery": "accent", "subscribe": "info", "unsubscribe": "violet"})
b.ts("SCP requests", "Requests the SCP received and forwarded, discoveries it sent to the NRF, and errors, per second "
     "(fivegs_scpfunction_requestsreceived, _requestsforwarded, _discoveriessent, _errors).", [
    (rate("fivegs_scpfunction_requestsreceived"), "received"),
    (rate("fivegs_scpfunction_requestsforwarded"), "forwarded"),
    (rate("fivegs_scpfunction_discoveriessent"), "discoveries"),
    (rate("fivegs_scpfunction_errors"), "errors"),
], unit="reqps", w=12, palette={"received": "accent", "forwarded": "ok", "discoveries": "info", "errors": "err"})
b.row("AUSF, UDM and UDR")
up(b, "AUSF metrics", f'{OPEN5GS},nf="ausf"', "Prometheus can read the AUSF's metrics server.", w=6)
b.stat("AUSF UE contexts", "UE authentication contexts the AUSF holds (fivegs_ausffunction_ue_contexts).",
       total("fivegs_ausffunction_ue_contexts"), w=6)
up(b, "UDM metrics", f'{OPEN5GS},nf="udm"', "Prometheus can read the UDM's metrics server.", w=6)
b.stat("UDM contexts", "UE contexts and sessions the UDM holds (fivegs_udmfunction_ue_contexts, _sessions).",
       [(total("fivegs_udmfunction_ue_contexts"), "UE contexts"), (total("fivegs_udmfunction_sessions"), "sessions")], w=6)
b.ts("AUSF authentications", "UE authentication requests the AUSF received, and those that succeeded or failed, per second.", [
    (rate("fivegs_ausffunction_ue_auth_req"), "requested"),
    (rate("fivegs_ausffunction_ue_auth_succ"), "succeeded"),
    (rate("fivegs_ausffunction_ue_auth_fail"), "failed"),
], unit="reqps", w=8, palette={"requested": "accent", "succeeded": "ok", "failed": "err"})
b.ts("UDM requests", "Authentication-info requests (ueau_get), AMF registrations (uecm_amfreg) and subscription data "
     "gets (sdm_get) the UDM handled, and the failed ones, per second.", [
    (rate("fivegs_udmfunction_ueau_get_req"), "auth info"),
    (rate("fivegs_udmfunction_ueau_get_fail"), "auth info failed"),
    (rate("fivegs_udmfunction_uecm_amfreg_req"), "AMF registration"),
    (rate("fivegs_udmfunction_uecm_amfreg_fail"), "AMF registration failed"),
    (rate("fivegs_udmfunction_sdm_get_req"), "SDM get"),
], unit="reqps", w=8, palette={"auth info": "accent", "auth info failed": "err", "AMF registration": "ok", "AMF registration failed": "warn", "SDM get": "info"})
b.ts("UDR queries", "Authentication, context, subscription and policy data queries the UDR answered, and lookups that "
     "found no subscriber in the database (db_notfound), per second.", [
    (rate("fivegs_udrfunction_authdata_req"), "auth data"),
    (rate("fivegs_udrfunction_contextdata_req"), "context data"),
    (rate("fivegs_udrfunction_subsdata_req"), "subscription data"),
    (rate("fivegs_udrfunction_policydata_req"), "policy data"),
    (rate("fivegs_udrfunction_db_notfound"), "not found"),
], unit="reqps", w=8, palette={"auth data": "accent", "context data": "info", "subscription data": "ok", "policy data": "violet", "not found": "warn"})
b.row("NSSF and BSF")
up(b, "NSSF metrics", f'{OPEN5GS},nf="nssf"', "Prometheus can read the NSSF's metrics server.", w=6)
up(b, "BSF metrics", f'{OPEN5GS},nf="bsf"', "Prometheus can read the BSF's metrics server.", w=6)
b.stat("Active bindings", "PCF session bindings the BSF holds (fivegs_bsffunction_active_bindings).",
       total("fivegs_bsffunction_active_bindings"), w=12)
b.ts("NSSF slice selections", "Network slice selection requests the NSSF received, and those that succeeded or failed, per second.", [
    (rate("fivegs_nssffunction_nsselection_req"), "requested"),
    (rate("fivegs_nssffunction_nsselection_succ"), "succeeded"),
    (rate("fivegs_nssffunction_nsselection_fail"), "failed"),
], unit="reqps", w=12, palette={"requested": "accent", "succeeded": "ok", "failed": "err"})
b.ts("BSF bindings", "PCF binding registrations and deregistrations, discovery requests and discoveries that found "
     "no binding (discovery_notfound), per second.", [
    (rate("fivegs_bsffunction_binding_registrations"), "registered"),
    (rate("fivegs_bsffunction_binding_deregistrations"), "deregistered"),
    (rate("fivegs_bsffunction_discovery_req"), "discovery"),
    (rate("fivegs_bsffunction_discovery_notfound"), "discovery, not found"),
], unit="reqps", w=12, palette={"registered": "ok", "deregistered": "warn", "discovery": "accent", "discovery, not found": "err"})
for _u, _t in NF5GC_BOARDS:
    b.link(_t, _u)
b.save("20-5gc.json")


# ---------------------------------------------------------------- EPC
b = Board("eo5gs-epc", "EPC: MME, HSS, PCRF and SGW",
          "The 4G core in detail: the MME's eNodeBs and UEs, the HSS's S6a (and Cx/SWx) Diameter traffic, the PCRF's "
          "Gx and Rx, and the SMF acting as PGW-C on S5-C. The SGW-C exports its own metrics (EasyCore-gOpen5GS "
          "fork); the SGW-U's relay counters are on the user plane board.",
          ["core", "epc", "mme", "hss", "pcrf"])
b.row("MME")
up(b, "MME metrics", f'{OPEN5GS},nf="mme"', "Prometheus can read the MME's metrics server.", w=5)
b.stat("eNodeBs", "eNodeBs with an S1 association (enb).", total("enb"), w=4)
b.stat("UEs on the RAN", "UEs with an S1 signalling connection (enb_ue).", total("enb_ue"), w=5)
b.stat("UE contexts", "UE contexts the MME holds, connected or idle (mme_session).", total("mme_session"), w=5)
b.stat("SGW-C, SGW-U", "The serving gateways' systemd services, SGW-C (control) and SGW-U (user plane); their metrics "
       "follow below and on the user plane board.",
       [(unit_state("open5gs-sgw[cu]d.service"), "{{nf}}")], mappings=UNITMAP, steps=UNITSTEPS, color="background", w=5)
b.ts("eNodeBs and UEs", "eNodeBs, UEs with a signalling connection, and UE contexts at the MME.", [
    (total("enb"), "eNodeBs"), (total("enb_ue"), "UEs connected"), (total("mme_session"), "UE contexts"),
], w=24, palette={"eNodeBs": "violet", "UEs connected": "accent", "UE contexts": "info"})
b.row("HSS (S6a)")
up(b, "HSS metrics", f'{OPEN5GS},nf="hss"', "Prometheus can read the HSS's metrics server.")
b.stat("Attached IMSIs", "IMSIs the HSS holds a serving MME for (hss_imsi).", total("hss_imsi"))
b.stat("Attaches (1 h)", "Update Location Requests answered in the last hour.", f'{inc1h("s6a_rx_ulr")} - {inc1h("s6a_rx_ulr_error")}')
b.stat("AIR errors (1 h)", "Authentication Information Requests answered with an error in the last hour.",
       inc1h("s6a_rx_air_error"), steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.stat("ULR errors (1 h)", "Update Location Requests answered with an error in the last hour.",
       inc1h("s6a_rx_ulr_error"), steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.stat("Unknown S6a commands (1 h)", "S6a requests the HSS did not recognise in the last hour.", inc1h("s6a_rx_unknown"),
       steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.ts("S6a requests received", "Requests from the MME (TS 29.272): AIR authentication vectors, ULR update location "
     "(attach), PUR purge (UE gone idle for long or detached), and answers to the HSS's own CLR and IDR.", [
    (rate("s6a_rx_air"), "AIR"), (rate("s6a_rx_ulr"), "ULR"), (rate("s6a_rx_pur"), "PUR"),
    (rate("s6a_rx_cla"), "CLA"), (rate("s6a_rx_ida"), "IDA"),
], unit="reqps", w=8)
b.ts("S6a errors", "S6a requests the HSS answered with an error, and answers that reported one.", [
    (rate("s6a_rx_air_error"), "AIR"), (rate("s6a_rx_ulr_error"), "ULR"), (rate("s6a_rx_pur_error"), "PUR"),
    (rate("s6a_rx_cla_error"), "CLA"), (rate("s6a_rx_ida_error"), "IDA"),
], unit="reqps", w=8, stack=True, bars=True)
b.ts("S6a messages sent", "Answers (AIA, ULA, PUA) and requests (CLR cancel location, IDR insert subscriber data after "
     "a subscriber change) the HSS sent.", [
    (rate("s6a_tx_aia"), "AIA"), (rate("s6a_tx_ula"), "ULA"), (rate("s6a_tx_pua"), "PUA"),
    (rate("s6a_tx_clr"), "CLR"), (rate("s6a_tx_idr"), "IDR"),
], unit="reqps", w=8)
b.ts("Cx and SWx", "IMS (Cx, from the I-/S-CSCF) and non-3GPP access (SWx, from an AAA) requests to this HSS. Zero when "
     "the IMS uses its own HSS, as EasyIMS does.", [
    (rate("cx_rx_mar"), "Cx MAR"), (rate("cx_rx_sar"), "Cx SAR"), (rate("cx_rx_uar"), "Cx UAR"),
    (rate("cx_rx_lir"), "Cx LIR"), (rate("swx_rx_mar"), "SWx MAR"), (rate("swx_rx_sar"), "SWx SAR"),
], unit="reqps", w=12)
b.ts("IMS identities", "IMSIs, IMPIs and IMPUs the HSS tracks (hss_imsi, hss_impi, hss_impu).", [
    (total("hss_imsi"), "IMSI"), (total("hss_impi"), "IMPI"), (total("hss_impu"), "IMPU"),
], w=12)
b.row("PCRF (Gx and Rx)")
up(b, "PCRF metrics", f'{OPEN5GS},nf="pcrf"', "Prometheus can read the PCRF's metrics server.")
b.stat("Gx CCR errors (1 h)", "Credit-Control Requests from the PGW-C answered with an error in the last hour.",
       inc1h("gx_rx_ccr_error"), steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.stat("Rx AAR errors (1 h)", "Rx Authorization Requests from the P-CSCF (VoLTE media) answered with an error in the "
       "last hour.", inc1h("rx_rx_aar_error"), steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.ts("Gx (PGW-C)", "Gx with the SMF as PGW-C (TS 29.212): Credit-Control Requests (session start, update, end) and "
     "answers; Re-Auth Requests the PCRF sent (policy pushed, e.g. a VoLTE bearer) and their answers.", [
    (rate("gx_rx_ccr"), "CCR received"), (rate("gx_tx_cca"), "CCA sent"), (rate("gx_rx_ccr_error"), "CCR errors"),
    (rate("gx_tx_rar"), "RAR sent"), (rate("gx_rx_raa"), "RAA received"), (rate("gx_tx_rar_error"), "RAR errors"),
], unit="reqps", w=12, palette={"CCR received": "accent", "CCA sent": "ok", "CCR errors": "err", "RAR sent": "info",
                                "RAA received": "violet", "RAR errors": "warn"})
b.ts("Rx (P-CSCF)", "Rx with the IMS P-CSCF (TS 29.214): AA requests for VoLTE media bearers, session terminations, and "
     "abort-session exchanges (Open5GS v2.8 counts STR errors and STA answers, not the STRs themselves).", [
    (rate("rx_rx_aar"), "AAR received"), (rate("rx_tx_aaa"), "AAA sent"), (rate("rx_rx_aar_error"), "AAR errors"),
    (rate("rx_tx_sta"), "STA sent"), (rate("rx_rx_str_error"), "STR errors"),
    (rate("rx_tx_sar"), "ASR sent"), (rate("rx_rx_asa"), "ASA received"),
], unit="reqps", w=12, palette={"AAR received": "accent", "AAA sent": "ok", "AAR errors": "err"})
b.row("PGW-C (SMF on S5-C)")
b.stat("PDN sessions", "GTPv2 sessions on S5-C/S11 (gtp2_sessions_active).", total("gtp2_sessions_active"), w=6)
b.stat("Bearers", "Bearers the SMF holds (bearers_active).", total("bearers_active"), w=6)
b.stat("GTP peers", "GTP-C peers (SGW-Cs) the SMF knows (gtp_peers_active).", total("gtp_peers_active"), w=6)
b.stat("Parse failures (1 h)", "S5-C messages the SMF could not parse in the last hour.", inc1h("s5c_rx_parse_failed"),
       w=6, steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.ts("S5-C sessions", "Create and Delete Session Requests the SMF (PGW-C) received from the SGW-C.", [
    (rate("s5c_rx_createsession"), "create"), (rate("s5c_rx_deletesession"), "delete"),
], unit="reqps", w=24, palette={"create": "accent", "delete": "info"})
b.row("SGW-C")
up(b, "SGW-C metrics", f'{OPEN5GS},nf="sgwc"', "Prometheus can read the SGW-C's metrics server.", w=6)
b.stat("SGW-C UEs", "UEs the SGW-C holds a context for (sgwc_ues).", total("sgwc_ues"), w=6)
b.stat("SGW-C sessions", "PDN sessions the SGW-C holds (sgwc_sessions).", total("sgwc_sessions"), w=6)
b.stat("SGW-C bearers", "Bearers the SGW-C holds (sgwc_bearers).", total("sgwc_bearers"), w=6)
b.ts("S11 Create Session", "Create Session Requests the SGW-C received from the MME on S11 and those that failed, per second "
     "(sgwc_s11_create_session_requests, _failures).", [
    (rate("sgwc_s11_create_session_requests"), "requests"),
    (rate("sgwc_s11_create_session_failures"), "failures"),
], unit="reqps", w=24, palette={"requests": "accent", "failures": "err"})
for _u, _t in NFEPC_BOARDS:
    b.link(_t, _u)
b.save("30-epc.json")


# ---------------------------------------------------------------- user plane
b = Board("eo5gs-user-plane", "User plane: UPF, N3 and S1-U",
          "The UPF's sessions and PFCP (N4), the traffic it forwards, measured on the host's interfaces: ogstun "
          "(the UEs' side) and the RAN-facing interfaces carrying N3 and S1-U GTP-U, and the EasyCore-gOpen5GS UPF's own "
          "GTP-U datapath counters. Open5GS's per-QoS N3 packet and volume counters are compiled out (they slow the "
          "data plane), so throughput comes from the kernel's interface counters.",
          ["core", "upf", "user-plane"])
b.row("UPF")
up(b, "UPF metrics", f'{OPEN5GS},nf="upf"', "Prometheus can read the UPF's metrics server.")
b.stat("Sessions", "Sessions the UPF forwards (fivegs_upffunction_upf_sessionnbr).", total("fivegs_upffunction_upf_sessionnbr"))
b.stat("QoS flows", "QoS flows the UPF enforces, all DNNs (fivegs_upffunction_upf_qosflows).", total("fivegs_upffunction_upf_qosflows"))
b.stat("PFCP associations", "Control-plane peers (SMFs, SGW-Cs) with a PFCP association to the UPF (pfcp_peers_active).",
       'sum(pfcp_peers_active{nf="upf"})')
b.stat("UE uplink now", "Bits per second the UEs send (ogstun receive).",
       f'sum(rate(node_network_receive_bytes_total{{device="ogstun"}}[{RI}])) * 8', unit="bps", graph=True)
b.stat("UE downlink now", "Bits per second the UEs receive (ogstun transmit).",
       f'sum(rate(node_network_transmit_bytes_total{{device="ogstun"}}[{RI}])) * 8', unit="bps", graph=True)
b.row("Throughput")
b.ts("UE traffic (ogstun)", "Traffic on ogstun, the UPF's TUN device: uplink (UEs to the data network, after GTP-U "
     "decapsulation) above the axis, downlink below. Bits per second.", [
    (f'sum(rate(node_network_receive_bytes_total{{device="ogstun"}}[{RI}])) * 8', "uplink"),
    (f'-sum(rate(node_network_transmit_bytes_total{{device="ogstun"}}[{RI}])) * 8', "downlink"),
], unit="bps", w=12, minv=None, palette={"uplink": "accent", "downlink": "info"})
b.ts("UE packets (ogstun)", "Packets per second on ogstun, uplink above the axis and downlink below.", [
    (f'sum(rate(node_network_receive_packets_total{{device="ogstun"}}[{RI}]))', "uplink"),
    (f'-sum(rate(node_network_transmit_packets_total{{device="ogstun"}}[{RI}]))', "downlink"),
], unit="pps", w=12, minv=None, palette={"uplink": "accent", "downlink": "info"})
b.ts("Traffic per interface", "Bits per second on every interface: the RAN-facing ones carry N3/S1-U GTP-U from the "
     "base stations, the data network side carries the UEs' traffic out (NAT or routed). Received above the axis, "
     "sent below.", [
    (f"sum by (device) (rate(node_network_receive_bytes_total{{{NETX}}}[{RI}])) * 8", "{{device}} in"),
    (f"-sum by (device) (rate(node_network_transmit_bytes_total{{{NETX}}}[{RI}])) * 8", "{{device}} out"),
], unit="bps", w=24, h=9, minv=None)
b.ts("Drops and errors", "Packets dropped or in error on ogstun and the other interfaces: a full TUN queue or ring "
     "buffer shows here first.", [
    (f"sum by (device) (rate(node_network_receive_drop_total{{{NETX}}}[{RI}]))", "{{device}} rx drop"),
    (f"sum by (device) (rate(node_network_transmit_drop_total{{{NETX}}}[{RI}]))", "{{device}} tx drop"),
    (f"sum by (device) (rate(node_network_receive_errs_total{{{NETX}}}[{RI}]))", "{{device}} rx errors"),
], unit="pps", w=12)
# The node exporter exposes /proc/net/snmp untyped and without _total, so
# rate() would carry a "might not be a counter" notice: deriv() gives the
# same per-second slope for a counter, clamped at 0 across a reboot.
b.ts("UDP errors (GTP-U)", "UDP datagrams the kernel could not deliver: GTP-U (UDP 2152) is lost here when the UPF or "
     "SGW-U falls behind.", [
    (f"clamp_min(sum(deriv(node_netstat_Udp_InErrors[{RI}])), 0)", "input errors"),
    (f"clamp_min(sum(deriv(node_netstat_Udp_RcvbufErrors[{RI}])), 0)", "receive buffer full"),
], unit="pps", w=12, palette={"input errors": "err", "receive buffer full": "warn"})
# EasyCore-gOpen5GS adds GTP-U datapath counters to the UPF (easycore_upf_*, already
# named with _total); stock Open5GS has none.
b.row("GTP-U datapath (EasyCore-gOpen5GS UPF)")
b.ts("GTP-U datagrams", "GTP-U datagrams the UPF received on N3/S1-U (before validation) and sent through its "
     "transmit batch queue, per second. From the EasyCore-gOpen5GS UPF's own counters, so it includes every tunnel the UPF "
     "serves whatever interface it arrives on.", [
    (f"sum(rate(easycore_upf_gtpu_received_datagrams_total[{RI}]))", "received"),
    (f"sum(rate(easycore_upf_gtpu_transmit_batch_datagrams_total[{RI}]))", "sent"),
], unit="pps", w=8, palette={"received": "accent", "sent": "info"})
b.ts("GTP-U drops", "Datagrams the UPF dropped: on receive (invalid size, or no buffer left) and on send (the "
     "transmit batch queue's send failed). Any steady rate here is lost user traffic.", [
    (f"sum(rate(easycore_upf_gtpu_receive_drops_total[{RI}]))", "receive"),
    (f"sum(rate(easycore_upf_gtpu_transmit_batch_drops_total[{RI}]))", "send"),
], unit="pps", w=8, palette={"receive": "err", "send": "warn"})
b.ts("Datagrams per system call", "How well the UPF batches: datagrams moved per receive and per transmit "
     "system call. Near 1 at low load; it rises under load as each call carries more datagrams, which is what keeps "
     "the UPF's CPU use down.", [
    (f"sum(rate(easycore_upf_gtpu_received_datagrams_total[{RI}])) / sum(rate(easycore_upf_gtpu_receive_calls_total[{RI}]))", "receive"),
    (f"sum(rate(easycore_upf_gtpu_transmit_batch_datagrams_total[{RI}])) / sum(rate(easycore_upf_gtpu_transmit_batch_calls_total[{RI}]))", "transmit"),
], unit="none", w=8)
b.ts("Multicast", "IP multicast the UPF replicates to UEs: packets accepted on trusted tunnels, copies handed to "
     "access delivery, copies buffered by the downlink FAR, and packets or copies denied by policy or lost to errors "
     "(copy allocation, TUN write or PFCP report). Flat at zero unless multicast is in use.", [
    (f"sum(rate(easycore_upf_multicast_ingress_total[{RI}]))", "accepted"),
    (f"sum(rate(easycore_upf_multicast_replicas_total[{RI}]))", "copies"),
    (f"sum(rate(easycore_upf_multicast_buffered_total[{RI}]))", "buffered"),
    (f"sum(rate(easycore_upf_multicast_drops_total[{RI}]))", "denied"),
    (f"sum(rate(easycore_upf_multicast_errors_total[{RI}]))", "errors"),
], unit="pps", w=24, h=7, palette={"denied": "warn", "errors": "err"})
# EasyCore-gOpen5GS native datapath counters, one series per worker (label "worker"), exported when the NF has a
# metrics server (the SGW-U's is on by default). The NF exposes them without _total; the open5gs scrape job adds it.
b.row("SGW-U relay (EasyCore-gOpen5GS native)")
up(b, "SGW-U metrics", f'{OPEN5GS},nf="sgwu"', "Prometheus can read the SGW-U's metrics server. No data means the SGW-U is not running or its metrics block is not deployed yet.")
b.ts("SGW-U relayed packets", "G-PDUs the SGW-U relay workers forwarded per second, toward the PGW-U/UPF (uplink, "
     "easycore_sgwu_relay_uplink_packets) and toward the eNB (downlink, easycore_sgwu_relay_downlink_packets).", [
    (rate("easycore_sgwu_relay_uplink_packets"), "uplink"),
    (rate("easycore_sgwu_relay_downlink_packets"), "downlink"),
], unit="pps", w=8, palette={"uplink": "accent", "downlink": "info"})
b.ts("SGW-U relayed bytes", "Payload bits per second the SGW-U relay forwarded, uplink and downlink "
     "(easycore_sgwu_relay_uplink_bytes, _downlink_bytes).", [
    (f"sum(rate(easycore_sgwu_relay_uplink_bytes[{RI}])) * 8", "uplink"),
    (f"sum(rate(easycore_sgwu_relay_downlink_bytes[{RI}])) * 8", "downlink"),
], unit="bps", w=8, palette={"uplink": "accent", "downlink": "info"})
b.ts("SGW-U packets by worker", "G-PDUs each relay worker forwarded per second, both directions "
     "(uplink plus downlink packets). Steering hashes the TEID, so one busy bearer stays on one worker.", [
    (f"sum by (worker) (rate(easycore_sgwu_relay_uplink_packets[{RI}]) + rate(easycore_sgwu_relay_downlink_packets[{RI}]))", "worker {{worker}}"),
], unit="pps", w=8)

b.ts("SGW-U transmit: sent", "Datagrams the kernel accepted from the relay workers when sending, per second, per worker and in total "
     "(easycore_sgwu_relay_transmit_sent).", [
    (rate("easycore_sgwu_relay_transmit_sent", "worker"), "worker {{worker}}"),
    (rate("easycore_sgwu_relay_transmit_sent"), "total"),
], unit="pps", w=12, palette={"total": "accent"})
b.ts("SGW-U transmit: send buffer full", "Calls that found the send buffer full (EAGAIN), waits for buffer space and those "
     "that ran out (easycore_sgwu_relay_transmit_eagain, _waits, _wait_timeouts), per second, all workers. EAGAIN and waits "
     "without timeouts is backpressure the wait absorbed.", [
    (rate("easycore_sgwu_relay_transmit_eagain"), "EAGAIN"),
    (rate("easycore_sgwu_relay_transmit_waits"), "waits"),
    (rate("easycore_sgwu_relay_transmit_wait_timeouts"), "wait timeouts"),
], unit="reqps", w=12, palette={"EAGAIN": "info", "waits": "warn", "wait timeouts": "err"})
b.ts("SGW-U transmit: drops and errors", "Datagrams not sent (easycore_sgwu_relay_transmit_drops, errors included) and "
     "datagrams the kernel refused on their own (easycore_sgwu_relay_transmit_errors), per second, all workers. Any steady rate "
     "is lost user traffic.", [
    (rate("easycore_sgwu_relay_transmit_drops"), "drops"),
    (rate("easycore_sgwu_relay_transmit_errors"), "errors"),
    (rate("easycore_sgwu_relay_drops"), "all packet drops"),
], unit="pps", w=12, palette={"drops": "warn", "errors": "err", "all packet drops": "err"})
b.ts("SGW-U transmit: drops by worker", "Datagrams each worker could not send (easycore_sgwu_relay_transmit_drops), per second.", [
    (rate("easycore_sgwu_relay_transmit_drops", "worker"), "worker {{worker}}"),
], unit="pps", w=12)
b.ts("SGW-U exception packets", "Packets the relay handed to the reference path (easycore_sgwu_relay_exception_packets), per second.", [
    (rate("easycore_sgwu_relay_exception_packets"), "exceptions"),
], unit="pps", w=12)
b.ts("SGW-U batching", "Datagrams per system call: sent per transmit batch and offered per receive batch "
     "(transmit_sent over transmit_batches, uplink plus downlink packets over receive_batches).", [
    (f"sum(rate(easycore_sgwu_relay_transmit_sent[{RI}])) / sum(rate(easycore_sgwu_relay_transmit_batches[{RI}]))", "transmit"),
    (f"sum(rate(easycore_sgwu_relay_uplink_packets[{RI}]) + rate(easycore_sgwu_relay_downlink_packets[{RI}])) / sum(rate(easycore_sgwu_relay_receive_batches[{RI}]))", "receive"),
], unit="none", w=12)
b.row("UPF native workers (EasyCore-gOpen5GS)")
b.ts("UPF native packets", "Packets the UPF's native workers forwarded per second: written to N6 (uplink, "
     "easycore_upf_native_uplink_packets) and sent on N3 (downlink, _downlink_packets). Flat at zero with the socket backend.", [
    (rate("easycore_upf_native_uplink_packets"), "uplink"),
    (rate("easycore_upf_native_downlink_packets"), "downlink"),
], unit="pps", w=8, palette={"uplink": "accent", "downlink": "info"})
b.ts("UPF native bytes", "Inner payload bits per second the UPF's native workers forwarded (easycore_upf_native_uplink_bytes, "
     "_downlink_bytes).", [
    (f"sum(rate(easycore_upf_native_uplink_bytes[{RI}])) * 8", "uplink"),
    (f"sum(rate(easycore_upf_native_downlink_bytes[{RI}])) * 8", "downlink"),
], unit="bps", w=8, palette={"uplink": "accent", "downlink": "info"})
b.ts("UPF native packets by worker", "Packets each native worker forwarded per second, both directions.", [
    (f"sum by (worker) (rate(easycore_upf_native_uplink_packets[{RI}]) + rate(easycore_upf_native_downlink_packets[{RI}]))", "worker {{worker}}"),
], unit="pps", w=8)

b.ts("UPF N3 transmit: sent", "Datagrams the kernel accepted from the native workers when sending, per second, per worker and in total "
     "(easycore_upf_native_transmit_sent).", [
    (rate("easycore_upf_native_transmit_sent", "worker"), "worker {{worker}}"),
    (rate("easycore_upf_native_transmit_sent"), "total"),
], unit="pps", w=12, palette={"total": "accent"})
b.ts("UPF N3 transmit: send buffer full", "Calls that found the send buffer full (EAGAIN), waits for buffer space and those "
     "that ran out (easycore_upf_native_transmit_eagain, _waits, _wait_timeouts), per second, all workers. EAGAIN and waits "
     "without timeouts is backpressure the wait absorbed.", [
    (rate("easycore_upf_native_transmit_eagain"), "EAGAIN"),
    (rate("easycore_upf_native_transmit_waits"), "waits"),
    (rate("easycore_upf_native_transmit_wait_timeouts"), "wait timeouts"),
], unit="reqps", w=12, palette={"EAGAIN": "info", "waits": "warn", "wait timeouts": "err"})
b.ts("UPF N3 transmit: drops and errors", "Datagrams not sent (easycore_upf_native_transmit_drops, errors included) and "
     "datagrams the kernel refused on their own (easycore_upf_native_transmit_errors), per second, all workers. Any steady rate "
     "is lost user traffic.", [
    (rate("easycore_upf_native_transmit_drops"), "drops"),
    (rate("easycore_upf_native_transmit_errors"), "errors"),
    (rate("easycore_upf_native_drops"), "all packet drops"),
], unit="pps", w=12, palette={"drops": "warn", "errors": "err", "all packet drops": "err"})
b.ts("UPF N3 transmit: drops by worker", "Datagrams each worker could not send (easycore_upf_native_transmit_drops), per second.", [
    (rate("easycore_upf_native_transmit_drops", "worker"), "worker {{worker}}"),
], unit="pps", w=12)
b.ts("UPF native fallback and stalls", "Packets queued for exceptional forwarding (easycore_upf_native_fallback_packets), "
     "local worker drops (_drops) and accounting queue backpressure events (_accounting_stalls), per second.", [
    (rate("easycore_upf_native_fallback_packets"), "fallback packets"),
    (rate("easycore_upf_native_drops"), "worker drops"),
    (rate("easycore_upf_native_accounting_stalls"), "accounting stalls"),
], unit="pps", w=24, palette={"worker drops": "err", "accounting stalls": "warn"})
b.row("N4 (PFCP)")
b.ts("N4 sessions at the UPF", "PFCP session establishments the UPF received, those it rejected (by cause, TS 29.244 "
     "8.2.1), and session reports it sent (usage reports, downlink data for idle UEs) and had answered.", [
    (rate("fivegs_upffunction_sm_n4sessionestabreq"), "establishments"),
    (rate("fivegs_upffunction_sm_n4sessionestabfail", "cause"), "rejected, cause {{cause}}"),
    (rate("fivegs_upffunction_sm_n4sessionreport"), "reports sent"),
    (rate("fivegs_upffunction_sm_n4sessionreportsucc"), "reports answered"),
], unit="reqps", w=12, palette={"establishments": "accent", "reports sent": "info", "reports answered": "ok"})
b.ts("QoS flows by DNN", "QoS flows per data network name (APN/DNN).", [
    ("sum by (dnn) (fivegs_upffunction_upf_qosflows)", "{{dnn}}"),
], w=12)
b.ts("Sessions", "UPF sessions and SMF PFCP sessions: they should match.", [
    (total("fivegs_upffunction_upf_sessionnbr"), "UPF"),
    (total("pfcp_sessions_active"), "SMF (PFCP)"),
], w=12, palette={"UPF": "ok", "SMF (PFCP)": "accent"})
b.ts("PFCP associations", "PFCP associations seen from the UPF and from the SMF.", [
    ('sum(pfcp_peers_active{nf="upf"})', "UPF"), ('sum(pfcp_peers_active{nf="smf"})', "SMF"),
], w=12, palette={"UPF": "ok", "SMF": "accent"})
b.save("40-user-plane.json")


# ---------------------------------------------------------------- routing
BGPSTATE = vmap({0: ("DOWN", "err"), 1: ("ESTABLISHED", "ok"), 2: ("ADMIN DOWN", "warn")})
OSPFSTATE = vmap({1: ("DOWN", "err"), 2: ("INIT", "warn"), 3: ("2-WAY", "accent"), 4: ("EXSTART", "warn"),
                  5: ("EXCHANGE", "warn"), 6: ("LOADING", "warn"), 7: ("FULL", "ok")})
PEER = "{{peer}} {{peer_desc}}"
b = Board("eo5gs-routing", "Routing: OSPF, BGP and BFD",
          "Dynamic routing through FRR (Network → Dynamic routing): OSPF carries the network functions' /32s, eBGP "
          "carries the UE pools to EasyIMS and the core routers (never OSPF), BFD speeds up failure detection. Empty "
          "while dynamic routing is off (L2 networking).",
          ["routing", "frr", "bgp", "ospf"])
b.row("FRR")
up(b, "FRR exporter", 'job="frr"', "Prometheus can read prometheus-frr-exporter. No data means dynamic routing is off.")
b.stat("FRR running", "The exporter can reach FRR's daemons.", "max(frr_status_up)", mappings=UPMAP, steps=UPSTEPS,
       color="background")
b.stat("BGP sessions up", "Neighbors in state Established, of all configured BGP neighbors.",
       [("count(frr_bgp_peer_state == 1) or vector(0)", "established"), ("count(frr_bgp_peer_state)", "configured")])
b.stat("OSPF neighbors Full", "OSPF adjacencies in state Full.", "count(frr_ospf_neighbor_state == 7) or vector(0)")
b.stat("BFD sessions up", "BFD sessions up, of all BFD sessions.",
       [("sum(frr_bfd_peer_state) or vector(0)", "up"), ("max(frr_bfd_peer_count)", "sessions")])
b.stat("Routes in the kernel", "Routes zebra installed in the kernel (FIB), IPv4 and IPv6.", "sum(frr_route_total_fib)")
b.row("BGP (UE pools)")
b.stat("Neighbor state", "Each BGP neighbor's session state (EasyIMS and the core routers).",
       [("max by (peer, peer_desc) (frr_bgp_peer_state)", PEER)],
       mappings=BGPSTATE, steps=UPSTEPS, color="background", w=24, h=5)
b.ts("Prefixes advertised", "Routes the core sends each neighbor: the UE pools (and, where configured, the service "
     "addresses). A drop to zero withdraws the UEs' reachability.", [
    ("max by (peer, peer_desc) (frr_bgp_peer_prefixes_advertised_count_total)", PEER),
], w=12)
b.ts("Prefixes received and accepted", "Routes each neighbor sends, and how many passed the import policy. A gap between "
     "the two is the filter at work.", [
    ("max by (peer, peer_desc) (frr_bgp_peer_prefixes_received_count_total)", "received " + PEER),
    ("max by (peer, peer_desc) (frr_bgp_peer_prefixes_accepted_count_total)", "accepted " + PEER),
], w=12)
b.ts("Session uptime", "Time since each session was established; a drop to zero is a reset.", [
    ("max by (peer, peer_desc) (frr_bgp_peer_uptime_seconds)", PEER),
], unit="s", w=12)
b.ts("BGP messages", "Messages per second from and to each neighbor (keepalives, updates), received above the axis.", [
    (f"sum by (peer, peer_desc) (rate(frr_bgp_peer_message_received_total[{RI}]))", "in " + PEER),
    (f"-sum by (peer, peer_desc) (rate(frr_bgp_peer_message_sent_total[{RI}]))", "out " + PEER),
], unit="ops", w=12, minv=None)
b.row("OSPF (service addresses)")
b.stat("Neighbor state", "Each OSPF neighbor's adjacency state (Full is up).",
       [("max by (neighbor, iface) (frr_ospf_neighbor_state)", "{{neighbor}} on {{iface}}")],
       mappings=OSPFSTATE, steps=[{"color": C["err"], "value": None}, {"color": C["ok"], "value": 7}],
       color="background", w=24, h=5)
b.ts("Adjacency changes", "OSPF neighbor state changes per hour: a flapping adjacency shows as repeated changes.", [
    ("sum by (neighbor, iface) (changes(frr_ospf_neighbor_state[1h]))", "{{neighbor}} on {{iface}}"),
], w=8, bars=True)
b.ts("Adjacencies", "Neighbors seen and adjacencies formed per interface.", [
    ("max by (area, iface) (frr_ospf_neighbors)", "seen {{iface}} area {{area}}"),
    ("max by (area, iface) (frr_ospf_neighbor_adjacencies)", "formed {{iface}} area {{area}}"),
], w=8)
b.ts("LSAs", "Link-state advertisements in each area's database.", [
    ("max by (area) (frr_ospf_area_lsa_number)", "area {{area}}"),
], w=8)
b.row("BFD and routes")
b.stat("BFD peers", "Each BFD session's state.", [("max by (peer, iface) (frr_bfd_peer_state)", "{{peer}} on {{iface}}")],
       mappings=UPMAP, steps=UPSTEPS, color="background", w=12, h=5)
b.ts("Route table", "Routes zebra knows (RIB) and installed (FIB), per address family.", [
    ("max by (afi) (frr_route_total)", "RIB {{afi}}"),
    ("max by (afi) (frr_route_total_fib)", "FIB {{afi}}"),
], w=12)
b.save("50-routing.json")


# ---------------------------------------------------------------- DNS
b = Board("eo5gs-dns", "DNS: BIND",
          "The appliance's BIND, which serves the 3GPP names (TS 23.003, 3gppnetwork.org) every network function uses "
          "to find its peers: queries by type, responses, errors and the zones' serials. From BIND's statistics "
          "channel through prometheus-bind-exporter.",
          ["dns", "bind"])
b.row("BIND")
up(b, "BIND exporter", 'job="bind"', "Prometheus can read prometheus-bind-exporter.")
b.stat("BIND answering", "The exporter can read BIND's statistics channel (bind_up).", "max(bind_up)",
       mappings=UPMAP, steps=UPSTEPS, color="background")
b.stat("Queries now", "Queries per second BIND receives, all types.", rate("bind_incoming_queries_total"), unit="reqps",
       graph=True)
b.stat("Failures (1 h)", "Queries that ended in SERVFAIL, NXDOMAIN or another failure in the last hour.",
       inc1h('bind_responses_total{result!="Success"}'), steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}])
b.stat("Recursive clients", "Clients waiting for a recursive answer (bind_recursive_clients).", "max(bind_recursive_clients)")
b.stat("Up since", "When BIND last started (bind_boot_time_seconds).", "max(bind_boot_time_seconds) * 1000", unit="dateTimeFromNow")
b.ts("Queries by type", "Queries received per record type: NAPTR and SRV (3GPP service discovery), A and AAAA.", [
    (rate("bind_incoming_queries_total", "type"), "{{type}}"),
], unit="reqps", w=12, stack=True)
b.ts("Responses", "Query outcomes: success, referral, NXDOMAIN (no such name), NXRRSET (no such record), SERVFAIL, "
     "FORMERR, other failures.", [
    (rate("bind_responses_total", "result"), "{{result}}"),
], unit="reqps", w=12, stack=True)
b.ts("Response codes", "Responses sent by DNS response code (only the codes sent in the time range).", [
    (active_rate("bind_response_rcodes_total", "rcode"), "{{rcode}}"),
], unit="reqps", w=8)
b.ts("Query errors", "Queries rejected or failed inside BIND, by reason (Rejected, Failure, Duplicate, Dropped...), and "
     "queries that needed recursion.", [
    (rate("bind_query_errors_total", "error"), "{{error}}"),
    (rate("bind_query_recursions_total"), "recursions"),
], unit="reqps", w=8)
b.ts("Requests by opcode", "Requests by DNS opcode: QUERY, NOTIFY, UPDATE (only the opcodes seen in the time range).", [
    (active_rate("bind_incoming_requests_total", "opcode"), "{{opcode}}"),
], unit="reqps", w=8)
b.row("Resolver and zones")
b.ts("Upstream queries", "Queries BIND's resolver sent to other servers, per view, and their errors.", [
    (rate("bind_resolver_queries_total", "view"), "{{view}}"),
    (rate("bind_resolver_query_errors_total", "view, error"), "{{view}} {{error}}"),
    (rate("bind_resolver_response_errors_total", "view, error"), "{{view}} response {{error}}"),
], unit="reqps", w=12)
b.ts("Upstream query time", "Median and 95th percentile of the resolver's upstream query time.", [
    (f"histogram_quantile(0.5, sum by (le) (rate(bind_resolver_query_duration_seconds_bucket[{RI}])))", "median"),
    (f"histogram_quantile(0.95, sum by (le) (rate(bind_resolver_query_duration_seconds_bucket[{RI}])))", "95th percentile"),
], unit="s", w=12)
b.bargauge("Zone serials", "Each zone's SOA serial: it changes when EasyOpen5GS rewrites the zone (a core deployment).",
           [("max by (zone_name, view) (bind_zone_serial)", "{{zone_name}} ({{view}})")], unit="none", w=12, h=7)
# BIND 9.20 has no task statistics (the exporter's "tasks" group answers
# 404), so named's own process figures stand in for them.
b.ts("named memory", "Resident memory of the named process, read by the exporter from BIND's PID file "
     "(/run/named/named.pid). Grows with the cache when recursion is on.", [
    ("max(bind_process_resident_memory_bytes)", "resident"),
], unit="bytes", w=6, h=7)
b.ts("named CPU", "CPU time the named process uses, in cores (1 = one core fully busy).", [
    (f"max(rate(bind_process_cpu_seconds_total[{RI}]))", "named"),
], unit="none", w=6, h=7)
b.save("60-dns.json")


# ---------------------------------------------------------------- MongoDB
b = Board("eo5gs-mongodb", "MongoDB: subscriber store",
          "MongoDB holds the subscribers every Open5GS function reads (the HSS, UDR and PCRF/PCF). Connections, "
          "operations, documents, memory and the WiredTiger cache, from serverStatus and dbStats, read by "
          "easyopen5gs-api on every scrape.",
          ["mongodb", "data"])
b.row("MongoDB")
up(b, "Metrics", 'job="mongodb"', "Prometheus can read easyopen5gs-api's MongoDB metrics (127.0.0.1:9216).")
b.stat("MongoDB answering", "easyopen5gs-api could read serverStatus (mongodb_up).", "max(mongodb_up)",
       mappings=UPMAP, steps=UPSTEPS, color="background")
b.stat("Subscribers", "Subscribers provisioned in the open5gs database.", "max(open5gs_subscribers)")
b.stat("Connections", "Open client connections (the Open5GS functions and EasyOpen5GS).",
       'max(mongodb_connections{state="current"})')
b.stat("Data size", "Uncompressed size of the open5gs database's documents.", "sum(mongodb_db_data_bytes)", unit="bytes")
b.stat("Up for", "Time since mongod started.", "max(mongodb_uptime_seconds)", unit="s")
b.ts("Operations", "Operations per second by type (serverStatus opcounters). The HSS, UDR and PCRF read subscribers "
     "with queries; provisioning writes with update and insert.", [
    (rate("mongodb_op_counters_total", "type"), "{{type}}"),
], unit="ops", w=12, stack=True)
b.ts("Documents", "Documents returned, inserted, updated and deleted per second.", [
    (rate("mongodb_document_ops_total", "op"), "{{op}}"),
], unit="ops", w=12)
b.ts("Connections", "Current, active and available connections.", [
    ('max(mongodb_connections{state="current"})', "current"),
    ('max(mongodb_connections{state="active"})', "active"),
], w=8, palette={"current": "accent", "active": "ok"})
b.ts("Memory", "mongod's resident memory, and the WiredTiger cache in use against its maximum.", [
    ('max(mongodb_memory_bytes{type="resident"})', "resident"),
    ('max(mongodb_wiredtiger_cache_bytes{type="used"})', "cache used"),
    ('max(mongodb_wiredtiger_cache_bytes{type="dirty"})', "cache dirty"),
    ('max(mongodb_wiredtiger_cache_bytes{type="max"})', "cache maximum"),
], unit="bytes", w=8, palette={"resident": "accent", "cache used": "info", "cache dirty": "warn", "cache maximum": "muted"})
b.ts("Network", "Bytes per second mongod received and sent.", [
    (f'sum(rate(mongodb_network_bytes_total{{direction="in"}}[{RI}]))', "in"),
    (f'-sum(rate(mongodb_network_bytes_total{{direction="out"}}[{RI}]))', "out"),
], unit="Bps", w=8, minv=None, palette={"in": "accent", "out": "info"})
b.ts("Storage", "The open5gs database: documents' size, disk space for the collections and the indexes.", [
    ("sum(mongodb_db_data_bytes)", "data"), ("sum(mongodb_db_storage_bytes)", "storage"),
    ("sum(mongodb_db_index_bytes)", "indexes"),
], unit="bytes", w=8)
b.ts("Lock queue", "Operations waiting for a lock: readers and writers. Anything but brief spikes means MongoDB is "
     "the bottleneck.", [
    (total("mongodb_global_lock_queue", "type"), "{{type}}"),
], w=8)
b.ts("Assertions", "Assertions per second by type: user assertions include failed queries and duplicate keys; regular "
     "and warning ones point at a server problem.", [
    (rate("mongodb_asserts_total", "type"), "{{type}}"),
], unit="ops", w=8)
b.save("70-mongodb.json")


# ---------------------------------------------------------------- host
b = Board("eo5gs-host", "Host",
          "The appliance itself: CPU, memory, disks, every network interface (ogstun, the RAN-facing and transit "
          "links), clock synchronisation, the core's systemd services and Prometheus.",
          ["host"])
b.row("Host")
up(b, "Host metrics", 'job="node"', "Prometheus can read the host metrics (node exporter).")
b.stat("CPU busy", "CPU in use, all cores.", f'100 * (1 - avg(rate(node_cpu_seconds_total{{mode="idle"}}[{RI}])))',
       unit="percent", graph=True, steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 70}, {"color": C["err"], "value": 90}])
b.stat("Memory used", "Memory in use (total minus available).",
       "100 * (1 - sum(node_memory_MemAvailable_bytes) / sum(node_memory_MemTotal_bytes))", unit="percent", graph=True,
       steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 80}, {"color": C["err"], "value": 95}])
b.stat("Root file system", "Space used on /.",
       f'100 * (1 - sum(node_filesystem_avail_bytes{{mountpoint="/",{FSX}}}) / sum(node_filesystem_size_bytes{{mountpoint="/",{FSX}}}))',
       unit="percent", steps=[{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 80}, {"color": C["err"], "value": 90}])
b.stat("Clock synchronised", "Whether the kernel clock is synchronised (chrony). Diameter, GTP and SBI timers and the "
       "logs' timestamps rely on it.", "max(node_timex_sync_status)",
       mappings=vmap({0: ("NO", "err"), 1: ("YES", "ok")}), steps=UPSTEPS, color="background")
b.stat("Uptime", "Time since the host booted.", "time() - max(node_boot_time_seconds)", unit="s")
b.ts("CPU by mode", "CPU time by mode, all cores.", [
    (f"sum by (mode) (rate(node_cpu_seconds_total{{mode!=\"idle\"}}[{RI}])) / scalar(count(count by (cpu) (node_cpu_seconds_total)))", "{{mode}}"),
], unit="percentunit", w=8, stack=True)
b.ts("Load", "Load averages.", [
    ("max(node_load1)", "1 min"), ("max(node_load5)", "5 min"), ("max(node_load15)", "15 min"),
], w=8, palette={"1 min": "accent", "5 min": "info", "15 min": "violet"})
b.ts("Memory", "Memory in use and available, and swap in use.", [
    ("sum(node_memory_MemTotal_bytes) - sum(node_memory_MemAvailable_bytes)", "used"),
    ("sum(node_memory_MemAvailable_bytes)", "available"),
    ("sum(node_memory_SwapTotal_bytes) - sum(node_memory_SwapFree_bytes)", "swap used"),
], unit="bytes", w=8, palette={"used": "accent", "available": "ok", "swap used": "warn"})
b.ts("File systems", "Space used on each file system.", [
    (f"100 * (1 - node_filesystem_avail_bytes{{{FSX}}} / node_filesystem_size_bytes{{{FSX}}})", "{{mountpoint}}"),
], unit="percent", w=8, maxv=100)
b.ts("Disk I/O", "Bytes read and written per second, per disk (written below the axis).", [
    (f"sum by (device) (rate(node_disk_read_bytes_total[{RI}]))", "{{device}} read"),
    (f"-sum by (device) (rate(node_disk_written_bytes_total[{RI}]))", "{{device}} written"),
], unit="Bps", w=8, minv=None)
b.ts("Disk busy", "Share of time each disk was busy.", [
    (f"sum by (device) (rate(node_disk_io_time_seconds_total[{RI}]))", "{{device}}"),
], unit="percentunit", w=8)
b.row("Network interfaces")
b.ts("Traffic per interface", "Bits per second per interface, ogstun (the UEs), the RAN-facing, transit and management "
     "links included: received above the axis, sent below.", [
    (f"sum by (device) (rate(node_network_receive_bytes_total{{{NETX}}}[{RI}])) * 8", "{{device}} in"),
    (f"-sum by (device) (rate(node_network_transmit_bytes_total{{{NETX}}}[{RI}])) * 8", "{{device}} out"),
], unit="bps", w=12, h=9, minv=None)
b.ts("Packets per interface", "Packets per second per interface, received above the axis, sent below.", [
    (f"sum by (device) (rate(node_network_receive_packets_total{{{NETX}}}[{RI}]))", "{{device}} in"),
    (f"-sum by (device) (rate(node_network_transmit_packets_total{{{NETX}}}[{RI}]))", "{{device}} out"),
], unit="pps", w=12, h=9, minv=None)
b.ts("Errors and drops", "Receive errors and drops per interface.", [
    (f"sum by (device) (rate(node_network_receive_errs_total{{{NETX}}}[{RI}]))", "{{device}} errors"),
    (f"sum by (device) (rate(node_network_receive_drop_total{{{NETX}}}[{RI}]))", "{{device}} drops"),
], unit="pps", w=12)
b.stat("Link state", "Whether each interface is up (operational state), ogstun and the core's dummy interface "
       "included.", [(f"max by (device) (node_network_up{{{NETX}}})", "{{device}}")],
       mappings=UPMAP, steps=UPSTEPS, color="background", w=12, h=8)
b.row("Core services (systemd)")
b.stat("Services", "Each core service's systemd state: running, failed or stopped (Open5GS, EasyOpen5GS, MongoDB, "
       "BIND, FRR, chrony, the monitoring stack).",
       [(unit_state(".+", label="unit", strip="(.+).service"), "{{unit}}")],
       mappings=UNITMAP, steps=UNITSTEPS, color="background", w=24, h=7,
       sizes={"titleSize": 13, "valueSize": 18})
b.ts("Service restarts", "systemd state changes of each core service (started or stopped), per interval: a "
     "crash-looping service shows as a steady run of bars; a deployment as one burst across the core.", [
    (f'sum by (name) (changes(node_systemd_unit_state{{state="active"}}[{RI}])) > 0', "{{name}}"),
], w=24, h=7, bars=True)
b.row("Prometheus")
b.ts("Scrape targets", "Scrape targets Prometheus reached on its last scrape (up) and those it could not (down). The "
     "table on the Dashboards page names each target and its last error.", [
    ("count(up == 1)", "up"),
    ("count(up == 0) or vector(0)", "down"),
], w=8, palette={"up": "ok", "down": "err"})
b.ts("Series in memory", "Time series in Prometheus's head block.", [("sum(prometheus_tsdb_head_series)", "series")], w=8)
b.ts("Storage", "Size of the persisted blocks, and the size limit (0: no limit).", [
    ("sum(prometheus_tsdb_storage_blocks_bytes)", "blocks"),
    ("sum(prometheus_tsdb_retention_limit_bytes)", "limit"),
], unit="bytes", w=8, palette={"blocks": "accent", "limit": "muted"})
b.save("80-host.json")


# ---------------------------------------------------------------- per-function boards
# One board for each function that exports its own metrics server in the
# EasyCore-gOpen5GS fork (names from src/<nf>/metrics.c at the pinned core, and
# src/sgwu/dataplane/relay.c for the SGW-U). Every board has a node picker
# (an HA pair runs the function on both nodes), the function's gauges, the
# rate of each counter, ratios where a request/success/failure set exists,
# and the process collector libprom exports on every metrics server.
def nfsel(nf):
    return f'{OPEN5GS},nf="{nf}",instance=~"$instance"'


def nfboard(uid, title, desc, nf, domain, tags):
    b = Board(uid, title, desc, ["core", domain, nf] + tags)
    b.instance_var(nf)
    if domain == "5gc":
        b.link("5GC board", "eo5gs-5gc")
    else:
        b.link("EPC board", "eo5gs-epc")
    b.link("Core overview", "eo5gs-overview")
    return b


def g(nf, m):
    """A gauge summed over the picked nodes."""
    return f"sum({m}{{{nfsel(nf)}}})"


def r(nf, m, by=""):
    """A counter's rate summed over the picked nodes."""
    grp = f" by ({by})" if by else ""
    return f"sum{grp}(rate({m}{{{nfsel(nf)}}}[{RI}]))"


def ratio(nf, num, den):
    return f"{r(nf, num)} / {r(nf, den)}"


def head(b, nf, label):
    """The first stats: is the metrics server up, and for how long has the process run."""
    up(b, f"{label} metrics", nfsel(nf), f"Prometheus can read the {label}'s metrics server on the picked nodes. "
       "No data means the function is not running or not deployed on this core.", w=6)
    b.stat(f"{label} uptime", f"How long the {label} process has run since it last started (process_start_time_seconds). "
           "One value per picked node.", [(f"time() - process_start_time_seconds{{{nfsel(nf)}}}", "{{instance}}")],
           unit="s", w=6, decimals=0)


def process_row(b, nf, label):
    b.row(f"{label} process")
    b.ts(f"{label} CPU", f"CPU the {label} process uses, as a share of one core (process_cpu_seconds_total), per node.", [
        (f"sum by (instance) (rate(process_cpu_seconds_total{{{nfsel(nf)}}}[{RI}]))", "{{instance}}"),
    ], unit="percentunit", w=6)
    b.ts(f"{label} memory", f"Resident and virtual memory of the {label} process (process_resident_memory_bytes, "
         "process_virtual_memory_bytes), per node.", [
        (f"max by (instance) (process_resident_memory_bytes{{{nfsel(nf)}}})", "resident {{instance}}"),
        (f"max by (instance) (process_virtual_memory_bytes{{{nfsel(nf)}}})", "virtual {{instance}}"),
    ], unit="bytes", w=6)
    b.ts(f"{label} open files", f"File descriptors the {label} process holds (process_open_fds) against its limit "
         "(process_max_fds). A climb toward the limit means a leak.", [
        (f"max by (instance) (process_open_fds{{{nfsel(nf)}}})", "open {{instance}}"),
        (f"max by (instance) (process_max_fds{{{nfsel(nf)}}})", "limit {{instance}}"),
    ], unit="short", w=6)
    b.ts(f"{label} restarts", f"The {label} process's start time (process_start_time_seconds), as the number of times it "
         "restarted in the dashboard's time range: a value above 0 means it restarted.", [
        (f"sum by (instance) (changes(process_start_time_seconds{{{nfsel(nf)}}}[$__range]))", "{{instance}}"),
    ], unit="short", w=6, bars=True)


WARN1 = [{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 1}]
PCT = [{"color": C["ok"], "value": None}, {"color": C["warn"], "value": 0.01}, {"color": C["err"], "value": 0.1}]

# ---- NRF
b = nfboard("eo5gs-nrf", "NRF: NF registry", "The NRF's registered network function instances and the registrations, "
            "discovery and subscription requests it handles. From the NRF's own metrics server (EasyCore-gOpen5GS fork).",
            "nrf", "5gc", ["sbi"])
head(b, "nrf", "NRF")
b.stat("NF instances", "NF instances registered at the NRF right now (fivegs_nrffunction_nf_instances).",
       g("nrf", "fivegs_nrffunction_nf_instances"), w=6, graph=True)
b.stat("Registrations (1 h)", "NF registrations the NRF accepted in the last hour (fivegs_nrffunction_nfregistrations).",
       f"sum(increase(fivegs_nrffunction_nfregistrations{{{nfsel('nrf')}}}[1h]))", w=6)
b.row("Requests")
b.ts("NF instances over time", "NF instances registered at the NRF. A drop means a function deregistered or its "
     "heartbeat lapsed.", [(g("nrf", "fivegs_nrffunction_nf_instances"), "instances")], w=8, palette={"instances": "accent"})
b.ts("Registrations", "NF registrations and deregistrations per second (fivegs_nrffunction_nfregistrations, "
     "_nfderegistrations). Steady registrations mean functions keep re-registering, often a sign of a restart loop.", [
    (r("nrf", "fivegs_nrffunction_nfregistrations"), "registrations"),
    (r("nrf", "fivegs_nrffunction_nfderegistrations"), "deregistrations"),
], unit="reqps", w=8, palette={"registrations": "ok", "deregistrations": "warn"})
b.ts("Discovery and subscriptions", "NF discovery requests, subscription requests and subscription cancellations the NRF "
     "handled, per second (fivegs_nrffunction_nfdiscoveryreq, _nfsubscriptionreq, _nfunsubscriptionreq).", [
    (r("nrf", "fivegs_nrffunction_nfdiscoveryreq"), "discovery"),
    (r("nrf", "fivegs_nrffunction_nfsubscriptionreq"), "subscribe"),
    (r("nrf", "fivegs_nrffunction_nfunsubscriptionreq"), "unsubscribe"),
], unit="reqps", w=8, palette={"discovery": "accent", "subscribe": "info", "unsubscribe": "violet"})
b.ts("Requests by kind", "Requests the NRF handled in each rate window, stacked, as a view of what the NRF spends "
     "its time on.", [
    (f"sum(increase(fivegs_nrffunction_nfdiscoveryreq{{{nfsel('nrf')}}}[{RI}]))", "discovery"),
    (f"sum(increase(fivegs_nrffunction_nfregistrations{{{nfsel('nrf')}}}[{RI}]))", "registrations"),
    (f"sum(increase(fivegs_nrffunction_nfsubscriptionreq{{{nfsel('nrf')}}}[{RI}]))", "subscribe"),
], unit="short", w=24, stack=True, bars=True, h=7)
process_row(b, "nrf", "NRF")
b.save("21-nrf.json")

# ---- SCP
b = nfboard("eo5gs-scp", "SCP: service communication proxy", "The SCP's requests received and forwarded, the "
            "discoveries it sent to the NRF and its routing errors. From the SCP's own metrics server (EasyCore-gOpen5GS fork).",
            "scp", "5gc", ["sbi"])
head(b, "scp", "SCP")
b.stat("Received (1 h)", "Requests the SCP received in the last hour (fivegs_scpfunction_requestsreceived).",
       f"sum(increase(fivegs_scpfunction_requestsreceived{{{nfsel('scp')}}}[1h]))", w=6)
b.stat("Errors (1 h)", "Requests the SCP could not route or forward in the last hour (fivegs_scpfunction_errors).",
       f"sum(increase(fivegs_scpfunction_errors{{{nfsel('scp')}}}[1h]))", w=6, steps=WARN1)
b.row("Requests")
b.ts("Requests", "Requests the SCP received and forwarded, and discoveries it sent to the NRF, per second "
     "(fivegs_scpfunction_requestsreceived, _requestsforwarded, _discoveriessent).", [
    (r("scp", "fivegs_scpfunction_requestsreceived"), "received"),
    (r("scp", "fivegs_scpfunction_requestsforwarded"), "forwarded"),
    (r("scp", "fivegs_scpfunction_discoveriessent"), "discoveries"),
], unit="reqps", w=12, palette={"received": "accent", "forwarded": "ok", "discoveries": "info"})
b.ts("Forwarded ratio", "Share of received requests the SCP forwarded (requestsforwarded / requestsreceived). "
     "Below 100% means requests were answered by the SCP itself or dropped.", [
    (ratio("scp", "fivegs_scpfunction_requestsforwarded", "fivegs_scpfunction_requestsreceived"), "forwarded"),
], unit="percentunit", w=6, maxv=1, palette={"forwarded": "ok"})
b.ts("Error ratio", "Share of received requests that ended in an SCP error (errors / requestsreceived).", [
    (ratio("scp", "fivegs_scpfunction_errors", "fivegs_scpfunction_requestsreceived"), "errors"),
], unit="percentunit", w=6, palette={"errors": "err"})
b.row("Errors")
b.ts("Errors", "Requests the SCP could not route or forward, per second (fivegs_scpfunction_errors). Any steady "
     "rate means a function the SCP routes to is unreachable or has not registered at the NRF.", [
    (r("scp", "fivegs_scpfunction_errors"), "errors"),
], unit="reqps", w=24, h=7, palette={"errors": "err"})
process_row(b, "scp", "SCP")
b.save("22-scp.json")

# ---- AUSF
b = nfboard("eo5gs-ausf", "AUSF: authentication server", "5G authentication at the AUSF: UE authentication "
            "requests, successes and failures, and the UE contexts it holds. From the AUSF's own metrics server "
            "(EasyCore-gOpen5GS fork).", "ausf", "5gc", ["sbi", "auth"])
head(b, "ausf", "AUSF")
b.stat("UE contexts", "UE authentication contexts the AUSF holds (fivegs_ausffunction_ue_contexts).",
       g("ausf", "fivegs_ausffunction_ue_contexts"), w=6, graph=True)
b.stat("Failures (1 h)", "UE authentications that failed in the last hour (fivegs_ausffunction_ue_auth_fail).",
       f"sum(increase(fivegs_ausffunction_ue_auth_fail{{{nfsel('ausf')}}}[1h]))", w=6, steps=WARN1)
b.row("Authentication")
b.ts("Authentications", "UE authentication requests the AUSF received, and those that succeeded or failed, per second.", [
    (r("ausf", "fivegs_ausffunction_ue_auth_req"), "requested"),
    (r("ausf", "fivegs_ausffunction_ue_auth_succ"), "succeeded"),
    (r("ausf", "fivegs_ausffunction_ue_auth_fail"), "failed"),
], unit="reqps", w=12, palette={"requested": "accent", "succeeded": "ok", "failed": "err"})
b.ts("Success and failure ratio", "Share of authentication requests that succeeded and that failed (succ / req, "
     "fail / req). A falling success ratio usually means wrong keys (K, OPc) or an out-of-sync SQN on some SIMs.", [
    (ratio("ausf", "fivegs_ausffunction_ue_auth_succ", "fivegs_ausffunction_ue_auth_req"), "success"),
    (ratio("ausf", "fivegs_ausffunction_ue_auth_fail", "fivegs_ausffunction_ue_auth_req"), "failure"),
], unit="percentunit", w=12, maxv=1, palette={"success": "ok", "failure": "err"})
b.ts("UE contexts over time", "UE authentication contexts the AUSF holds.", [
    (g("ausf", "fivegs_ausffunction_ue_contexts"), "contexts")], w=12, palette={"contexts": "accent"})
b.ts("Failures", "UE authentications that failed, per second (fivegs_ausffunction_ue_auth_fail).", [
    (r("ausf", "fivegs_ausffunction_ue_auth_fail"), "failed")], unit="reqps", w=12, palette={"failed": "err"})
process_row(b, "ausf", "AUSF")
b.save("23-ausf.json")

# ---- UDM
b = nfboard("eo5gs-udm", "UDM: unified data management", "The UDM's authentication-info requests, AMF "
            "registrations and subscription data gets, with their failures, and the UE contexts and sessions it "
            "holds. From the UDM's own metrics server (EasyCore-gOpen5GS fork).", "udm", "5gc", ["sbi"])
head(b, "udm", "UDM")
b.stat("UE contexts", "UE contexts the UDM holds (fivegs_udmfunction_ue_contexts).",
       g("udm", "fivegs_udmfunction_ue_contexts"), w=6, graph=True)
b.stat("Sessions", "Sessions the UDM holds (fivegs_udmfunction_sessions).",
       g("udm", "fivegs_udmfunction_sessions"), w=6, graph=True)
b.stat("Failures (1 h)", "Authentication-info and AMF-registration requests that failed in the last hour "
       "(ueau_get_fail, uecm_amfreg_fail).",
       f"sum(increase(fivegs_udmfunction_ueau_get_fail{{{nfsel('udm')}}}[1h])) + "
       f"sum(increase(fivegs_udmfunction_uecm_amfreg_fail{{{nfsel('udm')}}}[1h]))", w=6, steps=WARN1)
b.row("Requests")
b.ts("Requests", "Authentication-info requests (ueau_get), AMF registrations (uecm_amfreg) and subscription data gets "
     "(sdm_get) the UDM handled, per second.", [
    (r("udm", "fivegs_udmfunction_ueau_get_req"), "auth info"),
    (r("udm", "fivegs_udmfunction_uecm_amfreg_req"), "AMF registration"),
    (r("udm", "fivegs_udmfunction_sdm_get_req"), "SDM get"),
], unit="reqps", w=12, palette={"auth info": "accent", "AMF registration": "ok", "SDM get": "info"})
b.ts("Failure ratio", "Share of authentication-info and AMF-registration requests that failed (ueau_get_fail / "
     "ueau_get_req, uecm_amfreg_fail / uecm_amfreg_req).", [
    (ratio("udm", "fivegs_udmfunction_ueau_get_fail", "fivegs_udmfunction_ueau_get_req"), "auth info"),
    (ratio("udm", "fivegs_udmfunction_uecm_amfreg_fail", "fivegs_udmfunction_uecm_amfreg_req"), "AMF registration"),
], unit="percentunit", w=12, maxv=1, palette={"auth info": "err", "AMF registration": "warn"})
b.ts("Contexts and sessions", "UE contexts and sessions the UDM holds.", [
    (g("udm", "fivegs_udmfunction_ue_contexts"), "UE contexts"), (g("udm", "fivegs_udmfunction_sessions"), "sessions"),
], w=12, palette={"UE contexts": "accent", "sessions": "info"})
b.row("Errors")
b.ts("Failures", "Authentication-info and AMF-registration requests that failed, per second. Authentication-info "
     "failures are usually subscribers missing from the database or with bad keys.", [
    (r("udm", "fivegs_udmfunction_ueau_get_fail"), "auth info"),
    (r("udm", "fivegs_udmfunction_uecm_amfreg_fail"), "AMF registration"),
], unit="reqps", w=12, palette={"auth info": "err", "AMF registration": "warn"})
process_row(b, "udm", "UDM")
b.save("24-udm.json")

# ---- UDR
b = nfboard("eo5gs-udr", "UDR: unified data repository", "The UDR's data queries (authentication, context, "
            "subscription, policy) and lookups that found no subscriber in MongoDB. From the UDR's own metrics "
            "server (EasyCore-gOpen5GS fork).", "udr", "5gc", ["sbi", "mongodb"])
head(b, "udr", "UDR")
b.stat("Queries (1 h)", "Data queries the UDR answered in the last hour (authdata, contextdata, subsdata and "
       "policydata requests).",
       " + ".join(f"sum(increase(fivegs_udrfunction_{m}{{{nfsel('udr')}}}[1h]))"
                  for m in ("authdata_req", "contextdata_req", "subsdata_req", "policydata_req")), w=6)
b.stat("Not found (1 h)", "Lookups in the last hour that found no subscriber in the database "
       "(fivegs_udrfunction_db_notfound).", f"sum(increase(fivegs_udrfunction_db_notfound{{{nfsel('udr')}}}[1h]))",
       w=6, steps=WARN1)
b.row("Queries")
b.ts("Queries", "Authentication, context, subscription and policy data queries the UDR answered, per second.", [
    (r("udr", "fivegs_udrfunction_authdata_req"), "auth data"),
    (r("udr", "fivegs_udrfunction_contextdata_req"), "context data"),
    (r("udr", "fivegs_udrfunction_subsdata_req"), "subscription data"),
    (r("udr", "fivegs_udrfunction_policydata_req"), "policy data"),
], unit="reqps", w=12, palette={"auth data": "accent", "context data": "info", "subscription data": "ok", "policy data": "violet"})
b.ts("Not-found ratio", "Share of authentication data queries that found no subscriber (db_notfound / authdata_req). "
     "A steady share means SIMs that are not provisioned in MongoDB are trying to attach.", [
    (ratio("udr", "fivegs_udrfunction_db_notfound", "fivegs_udrfunction_authdata_req"), "not found"),
], unit="percentunit", w=12, palette={"not found": "warn"})
b.row("Errors")
b.ts("Subscribers not found", "Lookups that found no subscriber in the database, per second "
     "(fivegs_udrfunction_db_notfound).", [
    (r("udr", "fivegs_udrfunction_db_notfound"), "not found")], unit="reqps", w=24, h=7, palette={"not found": "warn"})
process_row(b, "udr", "UDR")
b.save("25-udr.json")

# ---- NSSF
b = nfboard("eo5gs-nssf", "NSSF: network slice selection", "The NSSF's slice selection requests, successes and "
            "failures. From the NSSF's own metrics server (EasyCore-gOpen5GS fork).", "nssf", "5gc", ["sbi", "slicing"])
head(b, "nssf", "NSSF")
b.stat("Selections (1 h)", "Slice selection requests the NSSF handled in the last hour.",
       f"sum(increase(fivegs_nssffunction_nsselection_req{{{nfsel('nssf')}}}[1h]))", w=6)
b.stat("Failures (1 h)", "Slice selections that failed in the last hour (fivegs_nssffunction_nsselection_fail).",
       f"sum(increase(fivegs_nssffunction_nsselection_fail{{{nfsel('nssf')}}}[1h]))", w=6, steps=WARN1)
b.row("Slice selection")
b.ts("Slice selections", "Network slice selection requests the NSSF received, and those that succeeded or failed, per second.", [
    (r("nssf", "fivegs_nssffunction_nsselection_req"), "requested"),
    (r("nssf", "fivegs_nssffunction_nsselection_succ"), "succeeded"),
    (r("nssf", "fivegs_nssffunction_nsselection_fail"), "failed"),
], unit="reqps", w=12, palette={"requested": "accent", "succeeded": "ok", "failed": "err"})
b.ts("Success and failure ratio", "Share of slice selection requests that succeeded and that failed. Failures mean "
     "a UE asked for a slice (S-NSSAI) the core does not offer.", [
    (ratio("nssf", "fivegs_nssffunction_nsselection_succ", "fivegs_nssffunction_nsselection_req"), "success"),
    (ratio("nssf", "fivegs_nssffunction_nsselection_fail", "fivegs_nssffunction_nsselection_req"), "failure"),
], unit="percentunit", w=12, maxv=1, palette={"success": "ok", "failure": "err"})
b.row("Errors")
b.ts("Failures", "Slice selections that failed, per second (fivegs_nssffunction_nsselection_fail).", [
    (r("nssf", "fivegs_nssffunction_nsselection_fail"), "failed")], unit="reqps", w=24, h=7, palette={"failed": "err"})
process_row(b, "nssf", "NSSF")
b.save("26-nssf.json")

# ---- BSF
b = nfboard("eo5gs-bsf", "BSF: binding support function", "The BSF's PCF session bindings, registrations, "
            "deregistrations and discovery requests. From the BSF's own metrics server (EasyCore-gOpen5GS fork).",
            "bsf", "5gc", ["sbi", "policy"])
head(b, "bsf", "BSF")
b.stat("Active bindings", "PCF session bindings the BSF holds (fivegs_bsffunction_active_bindings).",
       g("bsf", "fivegs_bsffunction_active_bindings"), w=6, graph=True)
b.stat("Not found (1 h)", "Discoveries in the last hour that found no binding (fivegs_bsffunction_discovery_notfound).",
       f"sum(increase(fivegs_bsffunction_discovery_notfound{{{nfsel('bsf')}}}[1h]))", w=6, steps=WARN1)
b.row("Bindings")
b.ts("Active bindings over time", "PCF session bindings the BSF holds.", [
    (g("bsf", "fivegs_bsffunction_active_bindings"), "bindings")], w=8, palette={"bindings": "accent"})
b.ts("Binding changes", "Binding registrations and deregistrations per second.", [
    (r("bsf", "fivegs_bsffunction_binding_registrations"), "registered"),
    (r("bsf", "fivegs_bsffunction_binding_deregistrations"), "deregistered"),
], unit="reqps", w=8, palette={"registered": "ok", "deregistered": "warn"})
b.ts("Discovery", "Discovery requests the BSF received, and those that found no binding, per second.", [
    (r("bsf", "fivegs_bsffunction_discovery_req"), "discovery"),
    (r("bsf", "fivegs_bsffunction_discovery_notfound"), "not found"),
], unit="reqps", w=8, palette={"discovery": "accent", "not found": "err"})
b.row("Errors")
b.ts("Not-found ratio", "Share of discovery requests that found no binding (discovery_notfound / discovery_req).", [
    (ratio("bsf", "fivegs_bsffunction_discovery_notfound", "fivegs_bsffunction_discovery_req"), "not found")],
    unit="percentunit", w=24, h=7, maxv=1, palette={"not found": "err"})
process_row(b, "bsf", "BSF")
b.save("27-bsf.json")

# ---- SGW-C
b = nfboard("eo5gs-sgwc", "SGW-C: serving gateway control plane", "The SGW-C's UEs, PDN sessions and bearers, and "
            "the S11 Create Session Requests it received from the MME with their failures. From the SGW-C's own "
            "metrics server (EasyCore-gOpen5GS fork).", "sgwc", "epc", ["s11"])
head(b, "sgwc", "SGW-C")
b.stat("UEs", "UEs the SGW-C holds a context for (sgwc_ues).", g("sgwc", "sgwc_ues"), w=6, graph=True)
b.stat("Sessions", "PDN sessions the SGW-C holds (sgwc_sessions).", g("sgwc", "sgwc_sessions"), w=6, graph=True)
b.stat("Bearers", "Bearers the SGW-C holds (sgwc_bearers).", g("sgwc", "sgwc_bearers"), w=6, graph=True)
b.stat("Create failures (1 h)", "S11 Create Session Requests that failed in the last hour (sgwc_s11_create_session_failures).",
       f"sum(increase(sgwc_s11_create_session_failures{{{nfsel('sgwc')}}}[1h]))", w=8, steps=WARN1)
b.row("Sessions")
b.ts("UEs, sessions and bearers", "UE contexts, PDN sessions and bearers the SGW-C holds.", [
    (g("sgwc", "sgwc_ues"), "UEs"), (g("sgwc", "sgwc_sessions"), "sessions"), (g("sgwc", "sgwc_bearers"), "bearers"),
], w=12, palette={"UEs": "accent", "sessions": "info", "bearers": "violet"})
b.ts("S11 Create Session", "Create Session Requests the SGW-C received from the MME on S11, and those that failed, per second.", [
    (r("sgwc", "sgwc_s11_create_session_requests"), "requests"),
    (r("sgwc", "sgwc_s11_create_session_failures"), "failures"),
], unit="reqps", w=12, palette={"requests": "accent", "failures": "err"})
b.row("Errors")
b.ts("Create Session failure ratio", "Share of S11 Create Session Requests that failed "
     "(sgwc_s11_create_session_failures / sgwc_s11_create_session_requests).", [
    (ratio("sgwc", "sgwc_s11_create_session_failures", "sgwc_s11_create_session_requests"), "failed")],
    unit="percentunit", w=12, h=7, maxv=1, palette={"failed": "err"})
b.ts("Create Session failures", "S11 Create Session Requests that failed, per second.", [
    (r("sgwc", "sgwc_s11_create_session_failures"), "failures")], unit="reqps", w=12, h=7, palette={"failures": "err"})
process_row(b, "sgwc", "SGW-C")
b.save("31-sgwc.json")

# ---- SGW-U
SW = "easycore_sgwu_relay_"
b = nfboard("eo5gs-sgwu", "SGW-U: serving gateway user plane", "The SGW-U relay's packets and bytes in each "
            "direction, its transmit path (batches, send buffer full, waits, drops, errors) and exception packets, "
            "per worker. From the SGW-U's own metrics server (EasyCore-gOpen5GS fork).", "sgwu", "epc", ["s1u", "userplane"])
head(b, "sgwu", "SGW-U")
b.stat("Uplink (pps)", "G-PDUs per second toward the PGW-U/UPF.", r("sgwu", SW + "uplink_packets"), unit="pps", w=6)
b.stat("Downlink (pps)", "G-PDUs per second toward the eNodeB.", r("sgwu", SW + "downlink_packets"), unit="pps", w=6)
b.stat("Drops (1 h)", "Datagrams the relay did not send in the last hour (easycore_sgwu_relay_drops).",
       f"sum(increase({SW}drops{{{nfsel('sgwu')}}}[1h]))", w=6, steps=WARN1)
b.row("Traffic")
b.ts("Packets", "G-PDUs the relay forwarded per second toward the PGW-U/UPF (uplink) and the eNodeB (downlink).", [
    (r("sgwu", SW + "uplink_packets"), "uplink"), (r("sgwu", SW + "downlink_packets"), "downlink"),
], unit="pps", w=8, palette={"uplink": "accent", "downlink": "info"})
b.ts("Throughput", "Payload bytes the relay forwarded per second, as bits (uplink_bytes, downlink_bytes).", [
    (f"{r('sgwu', SW + 'uplink_bytes')} * 8", "uplink"), (f"{r('sgwu', SW + 'downlink_bytes')} * 8", "downlink"),
], unit="bps", w=8, palette={"uplink": "accent", "downlink": "info"})
b.ts("Packets by worker", "Packets per second each relay worker handled, both directions. An uneven spread means "
     "the traffic hashes onto few workers.", [
    (f"sum by (worker) (rate({SW}uplink_packets{{{nfsel('sgwu')}}}[{RI}]) + rate({SW}downlink_packets{{{nfsel('sgwu')}}}[{RI}]))",
     "worker {{worker}}")], unit="pps", w=8)
b.row("Transmit path")
b.ts("Datagrams sent", "Datagrams the transmit path sent per second, per worker (transmit_sent).", [
    (r("sgwu", SW + "transmit_sent", "worker"), "worker {{worker}}")], unit="pps", w=8)
b.ts("Send buffer pressure", "How often the socket's send buffer was full (transmit_eagain), the worker waited for "
     "room (transmit_waits) and the wait timed out (transmit_wait_timeouts), per second. EAGAIN and waits are "
     "normal under load; timeouts are not.", [
    (r("sgwu", SW + "transmit_eagain"), "EAGAIN"), (r("sgwu", SW + "transmit_waits"), "waits"),
    (r("sgwu", SW + "transmit_wait_timeouts"), "wait timeouts"),
], unit="ops", w=8, palette={"EAGAIN": "warn", "waits": "info", "wait timeouts": "err"})
b.ts("Batch size", "Datagrams per transmit batch and per receive batch (sent / batches): a higher number means "
     "fewer system calls per packet.", [
    (f"{r('sgwu', SW + 'transmit_sent')} / {r('sgwu', SW + 'transmit_batches')}", "transmit"),
    (f"({r('sgwu', SW + 'uplink_packets')} + {r('sgwu', SW + 'downlink_packets')}) / {r('sgwu', SW + 'receive_batches')}", "receive"),
], unit="short", w=8, palette={"transmit": "accent", "receive": "info"})
b.row("Errors")
b.ts("Drops and errors", "Datagrams not sent (transmit_drops, errors included), datagrams the kernel refused "
     "(transmit_errors) and all packet drops (drops), per second. Any steady rate needs a look.", [
    (r("sgwu", SW + "transmit_drops"), "transmit drops"), (r("sgwu", SW + "transmit_errors"), "transmit errors"),
    (r("sgwu", SW + "drops"), "all drops"),
], unit="pps", w=12, h=7, palette={"transmit drops": "warn", "transmit errors": "err", "all drops": "violet"})
b.ts("Drops by worker", "Datagrams each worker could not send (transmit_drops), per second.", [
    (r("sgwu", SW + "transmit_drops", "worker"), "worker {{worker}}")], unit="pps", w=6, h=7)
b.ts("Exception packets", "Packets the relay handed to the reference path (exception_packets), per second.", [
    (r("sgwu", SW + "exception_packets"), "exceptions")], unit="pps", w=6, h=7, palette={"exceptions": "warn"})
process_row(b, "sgwu", "SGW-U")
b.save("32-sgwu.json")
