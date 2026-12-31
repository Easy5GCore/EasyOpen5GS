#!/usr/bin/env bash
# EasyOpen5GS installer.
#
# Installs and bootstraps the whole appliance on a fresh Ubuntu 26.04 host:
#   - Open5GS (every 4G and 5G network function, built from the pinned
#     EasyCore-gOpen5GS commit in packaging/open5gs, see its README; stopped until
#     the core is deployed) and
#     MongoDB 8.0, its subscriber store;
#   - the host services it relies on: MariaDB, chrony, nftables and FRR;
#   - EasyOpen5GS itself: the API and web UI, the privileged agent, the network
#     guard and the firewall unit.
# Then it prints the web UI's address and the one-time setup token. Everything
# else (networking, the core, subscribers) is done in the web UI's wizard.
#
# Run it from the extracted release directory:
#   sudo ./install.sh [--listen ADDRESS] [--port PORT] [--yes] [--answers FILE]
#                     [--upgrade] [--offline] [--job ID]
#
# Unattended (cloud-init): --answers FILE reads a JSON answer file (the address,
# the host name, a preseeded setup token hash, the owner preseed for claim at
# birth; see packaging/answers.sh and docs/guides/unattended-install.md), so the
# node comes up with no shell and EasyManager finishes the setup by API.
#
# Upgrade from a pushed release (EasyManager, POST /system/upgrade; the node's
# root agent runs exactly this):
#   sudo ./install.sh --yes --upgrade --offline --job ID
# --upgrade refuses a host with no EasyOpen5GS on it and never prompts;
# --offline uses only what is in the release directory (the prebuilt core, no
# GitHub, no third-party repositories; Ubuntu's own archive may still be asked
# for a package that is missing); --job ID prints "EASYJOB progress=N step=..."
# lines the agent turns into the job's progress. Over SSH this is still the
# break-glass way: extract the tarball and run it by hand.
#
# Running it again upgrades EasyOpen5GS in place: configuration, the database,
# the encryption key and a deployed core are kept. Only the EasyOpen5GS API and
# agent restart; running core services are not touched. On a node of an HA
# pair the pair is in maintenance mode for the upgrade (roles frozen), and the
# HA controller restarts only when its binary or unit changed.
#
# OS updates: Ubuntu keeps installing security updates by itself, but the
# installer makes needrestart list instead of restart and stops unattended-
# upgrades from rebooting. The operator restarts services (System > Host).
set -euo pipefail

# apt_update [apt-get update args]: DPkg::Lock::Timeout covers only the dpkg
# lock, not the apt lists lock, so another apt (the apt-daily timer) updating
# at the same moment fails "apt-get update" at once. Wait for it (10 s steps,
# up to 15 minutes); any other failure fails at once.
# shellcheck disable=SC2120
apt_update() {
	local out rc=0 waited=0 step="${APT_LOCK_WAIT:-10}" pid
	while :; do
		rc=0
		out=$(apt-get -q -o DPkg::Lock::Timeout=900 update "$@" 2>&1) || rc=$?
		[ -z "$out" ] || printf '%s\n' "$out"
		[ "$rc" -ne 0 ] || return 0
		printf '%s' "$out" | grep -Eq 'Could not get lock|Unable to lock' || return "$rc"
		[ "$waited" -lt 900 ] || return "$rc"
		pid=$(printf '%s' "$out" | sed -n 's/.*held by process \([0-9][0-9]*\).*/\1/p' | head -n 1)
		echo "waiting for another apt process (${pid:+pid $pid: $(ps -o args= -p "$pid" 2>/dev/null || true)})" >&2
		sleep "$step"
		waited=$((waited + step))
	done
}

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LOG=/var/log/easyopen5gs-install.log
PORT=8443
LISTEN=""
ASSUME_YES=0
FORCE_OS=0
PORT_SET=0
ANSWERS=""
KEEP_ANSWERS=0
UPGRADE=0
OFFLINE="${EASY_OFFLINE:-0}"
JOB=""

usage() {
	cat <<'EOF'
Usage: sudo ./install.sh [options]

  --listen ADDRESS     Address the web UI listens on. Default: the address of
                       the interface that holds the default route. EasyOpen5GS
                       never listens on all addresses by default.
  --port PORT          Web UI port (default 8443).
  --yes                Don't ask for confirmation.
  --force-os           Install on a release other than Ubuntu 26.04 (unsupported).
  --answers FILE       Unattended: read the answers (JSON) from FILE (implies --yes).
                       Flags win over the file. A file with an owner preseed is
                       shredded once its contents are in place (--keep-answers: not).
  --keep-answers       Do not shred the answer file.
  --upgrade            Only upgrade an installed EasyOpen5GS (refuse a first install); implies --yes.
  --offline            Use only this release directory: the prebuilt core in packaging/open5gs/prebuilt,
                       no GitHub and no third-party package repositories.
  --job ID             Print "EASYJOB progress=N step=TEXT" lines for the node agent (job ID).
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--listen) LISTEN="${2:?--listen needs an address}"; shift 2 ;;
	--port) PORT="${2:?--port needs a number}"; PORT_SET=1; shift 2 ;;
	--answers) ANSWERS="${2:?--answers needs a file}"; ASSUME_YES=1; shift 2 ;;
	--keep-answers) KEEP_ANSWERS=1; shift ;;
	--yes | -y) ASSUME_YES=1; shift ;;
	--force-os) FORCE_OS=1; shift ;;
	--upgrade) UPGRADE=1; ASSUME_YES=1; shift ;;
	--offline) OFFLINE=1; shift ;;
	--job) JOB="${2:?--job needs an id}"; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
	esac
done

bold=$(tput bold 2>/dev/null || true)
reset=$(tput sgr0 2>/dev/null || true)
# step prints a heading; with --job it also prints the progress line the node
# agent parses (10 to 95 over the 16 steps of an install, never past 95: the
# agent adds the health gate and the final 100).
STEPS_DONE=0
step() {
	printf '%s==>%s %s\n' "$bold" "$reset" "$*"
	echo "==> $*" >>"$LOG"
	STEPS_DONE=$((STEPS_DONE + 1))
	[ -z "$JOB" ] || printf 'EASYJOB progress=%d step=%s\n' "$((10 + STEPS_DONE * 85 / 18 > 95 ? 95 : 10 + STEPS_DONE * 85 / 18))" "$*"
}
note() { printf '    %s\n' "$*"; echo "    $*" >>"$LOG"; }
die() {
	printf 'install: %s\n' "$*" >&2
	echo "install: $*" >>"$LOG" 2>/dev/null || true
	exit 1
}
# run executes a command with its output in the log; on failure it shows the
# end of the log and stops.
run() {
	echo "+ $*" >>"$LOG"
	if ! "$@" >>"$LOG" 2>&1; then
		echo "install: '$*' failed. The end of $LOG:" >&2
		tail -n 25 "$LOG" >&2
		exit 1
	fi
}

# ---------------------------------------------------------------- pre-flight

[ "$(id -u)" -eq 0 ] || die "run as root (sudo ./install.sh)"
case "$JOB" in *[!A-Za-z0-9]*) die "--job: the id must be letters and digits" ;; esac
if [ "$UPGRADE" -eq 1 ]; then
	[ -x /usr/bin/easyopen5gs-api ] && [ -f /etc/easyopen5gs/easyopen5gs.yaml ] ||
		die "--upgrade: EasyOpen5GS is not installed on this host (run ./install.sh without --upgrade for a first install)"
	exec </dev/null
fi
if [ "$OFFLINE" -eq 1 ]; then export EASY_OFFLINE=1; fi
export EASY_PREBUILT_DIR="$HERE/packaging/open5gs/prebuilt"
: >>"$LOG" && chmod 0600 "$LOG"
echo "---- $(date -Is) easyopen5gs install $(cat "$HERE/VERSION" 2>/dev/null || echo unknown)" >>"$LOG"

for f in bin/easyopen5gs-api bin/easyopen5gs-agent bin/easyopen5gsctl packaging/answers.sh packaging/sql/bootstrap.sql packaging/etc/easyopen5gs.yaml packaging/coredump/setup-coredump.sh packaging/frr/install-frr.sh; do
	[ -e "$HERE/$f" ] || die "$f is missing: run this from an extracted release (make dist builds one)"
done

# The answer file (unattended install): read and checked first, so a mistake in
# it stops the install before anything changes. Flags win over the file.
ANS_PRODUCT=easyopen5gs
ANS_SUPPORTED="listen port hostname timezone setup_token_sha256 owner_preseed release"
ANS_KEEP="$KEEP_ANSWERS"
# shellcheck source=packaging/answers.sh
. "$HERE/packaging/answers.sh"
if [ -n "$ANSWERS" ]; then
	step "Reading the answer file $ANSWERS"
	answers_load "$ANSWERS" || die "the answer file is not usable (nothing was changed)"
	[ -n "$LISTEN" ] || LISTEN="$A_LISTEN"
	if [ "$PORT_SET" -eq 0 ] && [ -n "$A_PORT" ]; then PORT="$A_PORT"; fi
	note "answers: listen=${A_LISTEN:--} port=${A_PORT:--} hostname=${A_HOSTNAME:--} timezone=${A_TIMEZONE:--} setup token hash=$([ -n "$A_TOKEN_SHA" ] && echo yes || echo no) owner preseed=$([ "$A_HAS_PRESEED" = 1 ] && echo yes || echo no)"
fi

step "Checking the host"
[ -d /run/systemd/system ] || die "systemd is not running"
. /etc/os-release
if [ "${ID:-}" != ubuntu ] || [ "${VERSION_ID:-}" != "26.04" ]; then
	[ "$FORCE_OS" -eq 1 ] || die "EasyOpen5GS supports Ubuntu 26.04; this is ${PRETTY_NAME:-unknown} (--force-os to try anyway)"
	note "unsupported release ${PRETTY_NAME:-unknown}: continuing because of --force-os"
fi
arch=$(dpkg --print-architecture)
[ "$arch" = amd64 ] || die "EasyOpen5GS supports amd64; this host is $arch"
mem_mb=$(awk '/^MemTotal:/ {print int($2/1024)}' /proc/meminfo)
[ "$mem_mb" -ge 3500 ] || die "at least 4 GB of memory is needed; this host has ${mem_mb} MB"
free_gb=$(df -P -BG / | awk 'NR==2 {gsub("G","",$4); print $4}')
[ "$free_gb" -ge 8 ] || die "at least 8 GB free on / is needed; there are ${free_gb} GB"
case "$PORT" in '' | *[!0-9]*) die "--port must be a number" ;; esac
note "${PRETTY_NAME}, ${arch}, ${mem_mb} MB memory, ${free_gb} GB free"

# The web UI listens on one explicit address: the one given, the one already
# configured, or the address of the interface holding the default route.
CONF=/etc/easyopen5gs/easyopen5gs.yaml
configured=""
if [ -f "$CONF" ]; then
	configured=$(sed -n 's/^[[:space:]]*listen:[[:space:]]*\([^[:space:]#]*\).*/\1/p' "$CONF" | head -n1)
fi
default_addr() {
	local fam dev a
	for fam in -4 -6; do
		dev=$(ip "$fam" -o route show default 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "dev") {print $(i + 1); exit}}')
		[ -n "$dev" ] || continue
		a=$(ip "$fam" -o addr show dev "$dev" scope global 2>/dev/null | awk '{split($4, p, "/"); print p[1]; exit}')
		[ -n "$a" ] && { echo "$a"; return; }
	done
}
if [ -n "$LISTEN" ]; then
	listen_addr="$LISTEN"
elif [ -n "$configured" ]; then
	listen_addr=""
else
	listen_addr=$(default_addr)
	[ -n "$listen_addr" ] || die "no default route to pick the web UI address from: pass --listen ADDRESS"
fi
if [ -n "$listen_addr" ]; then
	case "$listen_addr" in
	0.0.0.0 | :: | "[::]") die "listening on all addresses is not allowed; give one address" ;;
	esac
	ip -o addr show | awk '{split($4, p, "/"); print p[1]}' | grep -qxF "$listen_addr" ||
		die "$listen_addr is not an address of this host"
	case "$listen_addr" in
	*:*) listen="[$listen_addr]:$PORT" url="https://[$listen_addr]:$PORT/" ;;
	*) listen="$listen_addr:$PORT" url="https://$listen_addr:$PORT/" ;;
	esac
else
	listen="$configured"
	url="https://$configured/"
fi
note "web UI: $url"

if [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
	echo
	echo "This installs Open5GS (every 4G/5G network function), MongoDB 8.0, MariaDB, FRR, chrony, nftables, Prometheus and Grafana,"
	echo "and EasyOpen5GS, which then manages this host's network, firewall and services."
	read -r -p "Continue? [y/N] " ok
	case "$ok" in y | Y | yes | YES) ;; *) die "cancelled" ;; esac
fi

if [ -n "$ANSWERS" ]; then
	step "Applying the answers (host name, time zone)"
	answers_apply_host || die "setting the host name or the time zone failed (see the messages above)"
fi

# ------------------------------------------------------------- HA pair

# A node of an HA pair (it has a node identity): freeze the pair's roles for
# the upgrade, through the HA controller's control socket. The mode reaches
# the peer with the next heartbeat and is lifted at the end. If the
# controller is not running there is nothing to freeze. A pair the operator
# had already put in maintenance mode stays in it: the upgrade lifts only
# the mode it set. The installer leaves a marker file when it sets the mode, so
# a rerun after an unfinished upgrade (the mode stays on, deliberately) knows
# the mode is its own and lifts it.
HA_NODE=/etc/easyopen5gs/node.yaml
HA_SOCK=/run/easyopen5gs/ha/control.sock
HA_MAINT=0
HA_MARK=/var/lib/easyopen5gs/ha-maintenance-by-install
ha_maintenance() {
	curl -sf --max-time 10 --unix-socket "$HA_SOCK" -X POST -H 'Content-Type: application/json' \
		-d "{\"on\": $1}" http://ha/maintenance >>"$LOG" 2>&1
}
# ha_in_maintenance: the pair is in maintenance mode already (the operator's).
ha_in_maintenance() {
	curl -sf --max-time 10 --unix-socket "$HA_SOCK" http://ha/status 2>>"$LOG" | grep -q '"maintenance": *true'
}
ha_note_on_exit() {
	local rc=$?
	if [ "$rc" -ne 0 ] && [ "$HA_MAINT" -eq 1 ]; then
		{
			echo "install: the HA pair is still in maintenance mode (no automatic failover)."
			echo "  Take it out when done: System > High availability, or just run the installer again."
			echo "  curl --unix-socket $HA_SOCK -X POST -d '{\"on\": false}' http://ha/maintenance"
		} | tee -a "$LOG" >&2 || true
	fi
}
trap ha_note_on_exit EXIT
if [ -f "$HA_NODE" ] && [ -S "$HA_SOCK" ]; then
	if ha_in_maintenance; then
		if [ -f "$HA_MARK" ]; then
			step "HA pair: in maintenance mode from an earlier unfinished upgrade (lifted at the end)"
			HA_MAINT=1
		else
			step "HA pair: already in maintenance mode (it stays on after the upgrade)"
		fi
	else
		# Not in maintenance: a leftover marker is stale (the operator lifted it).
		rm -f "$HA_MARK"
		step "HA pair: maintenance mode for the upgrade (roles frozen)"
		ha_maintenance true || die "the HA controller did not accept maintenance mode: fix it (journalctl -u easyopen5gs-ha) or stop easyopen5gs-ha.service first"
		HA_MAINT=1
		mkdir -p "${HA_MARK%/*}"
		echo "$(date -Is) $(cat "$HERE/VERSION" 2>/dev/null || echo unknown)" >"$HA_MARK"
	fi
fi
# The controller runs the agent binary: restart it only when that or its
# unit changes (a restart is harmless, but there is no reason for one).
ha_fingerprint() { { cat /usr/bin/easyopen5gs-agent /etc/systemd/system/easyopen5gs-ha.service 2>/dev/null || true; } | sha256sum | cut -d' ' -f1; }
HA_BEFORE=$(ha_fingerprint)

# ------------------------------------------------------------- OS update policy

# Ubuntu's automatic updates keep installing security fixes, but nothing may
# restart the core's services or reboot the host on its own (it drops every
# phone): needrestart only lists, unattended-upgrades never reboots. Done
# before any package is installed, because apt runs needrestart after each
# install. Both files are rewritten on every run (idempotent) and sit next to
# the distribution's files without editing them.
step "Setting the OS update policy (updates install, nothing restarts or reboots by itself)"
for f in packaging/etc/needrestart-easyopen5gs.conf packaging/etc/apt-easyopen5gs-os-updates; do
	[ -e "$HERE/$f" ] || die "$f is missing: run this from an extracted release (make dist builds one)"
done
run install -d -m 0755 /etc/needrestart/conf.d /etc/apt/apt.conf.d
run install -m 0644 "$HERE/packaging/etc/needrestart-easyopen5gs.conf" /etc/needrestart/conf.d/50-easyopen5gs.conf
run install -m 0644 "$HERE/packaging/etc/apt-easyopen5gs-os-updates" /etc/apt/apt.conf.d/52easyopen5gs-os-updates

# ------------------------------------------------------------------ packages

export DEBIAN_FRONTEND=noninteractive
APT=(apt-get -y -q -o DPkg::Lock::Timeout=900 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold --no-install-recommends)
# sqlite3: full backups copy Grafana's database with SQLite's online backup (ADR-0032).
# iperf3: the built-in iperf3 server runs the Ubuntu package's binary (3.20 on 26.04, with --json-stream)
# from the agent's own unit, so the package's daemon stays off (see below).
# wireguard-tools: wg(8) shows the HA pair link (systemd-networkd runs it).
HOST_PKGS=(mariadb-server chrony nftables iproute2 iputils-ping traceroute mtr-tiny bind9-dnsutils ca-certificates curl gnupg tcpdump software-properties-common sqlite3 iperf3 wireguard-tools)

# Installed, held or not: a rerun holds the Open5GS packages ("hold ok
# installed"), and must not take them for a first install.
# pkg_present PKG: PKG is installed, or an installed package Provides that name
# (on newer Ubuntu a name such as dnsutils is only a virtual/transitional name).
pkg_present() {
	dpkg-query -W -f='${Status}' "$1" 2>/dev/null | grep -Eq '^(install|hold) ok installed$' && return 0
	dpkg-query -W -f='${Status}\t${Provides}\n' 2>/dev/null | awk -F'\t' -v want="$1" '
		$1 ~ /^(install|hold) ok installed$/ {
			n = split($2, a, /, */)
			for (i = 1; i <= n; i++) { sub(/[ \t]*\(.*$/, "", a[i]); if (a[i] == want) { found = 1; exit } }
		}
		END { exit found ? 0 : 1 }'
}
installed() { pkg_present "$1"; }

# have_pkgs PKG...: every one is installed (offline, nothing then needs the archive).
have_pkgs() { local p; for p in "$@"; do installed "$p" || return 1; done; }

step "Installing host services (MariaDB, chrony, nftables)"
host_pkgs_present=0
if [ "$OFFLINE" -eq 1 ] && have_pkgs "${HOST_PKGS[@]}"; then
	host_pkgs_present=1
	note "offline: the host packages are installed"
else
	run apt_update
fi
# The iperf3 package asks whether to start its own daemon: no. EasyOpen5GS runs
# its iperf3 servers itself (easyopen5gs-iperf3.service), only on the UE pools'
# gateway addresses, when the iperf3 server is turned on in the core plan.
run sh -c "echo 'iperf3 iperf3/start_daemon boolean false' | debconf-set-selections"
[ "$host_pkgs_present" -eq 1 ] || run "${APT[@]}" install "${HOST_PKGS[@]}"
run systemctl enable --now mariadb.service chrony.service
# The package's own unit (a wildcard listener) must never run, whatever the install did.
systemctl disable --now iperf3.service >>"$LOG" 2>&1 || true

# Crashes: systemd-coredump records each one in the journal and keeps the
# cores compressed, within size caps.
step "Setting up crash recording (systemd-coredump, size caps)"
run bash "$HERE/packaging/coredump/setup-coredump.sh"

# The sctp module, loaded now and at every boot: the net.sctp.* sysctl keys
# (SCTP path-MTU probing, in 90-easyopen5gs.conf) exist only while it is loaded,
# and systemd-sysctl runs before the MME or AMF would load it.
step "Loading the SCTP kernel module (needed for the S1AP/NGAP sysctl)"
run sh -c "echo sctp > /etc/modules-load.d/easyopen5gs-sctp.conf"
modprobe sctp >>"$LOG" 2>&1 || note "sctp module not loadable here; SCTP path-MTU probing is applied once it loads"

# MongoDB holds the subscribers every Open5GS NF reads. MongoDB publishes no
# 26.04 (resolute) suite; the noble build runs fine.
step "Installing MongoDB 8.0 (the subscriber store)"
if [ "$OFFLINE" -eq 1 ] && installed mongodb-org; then
	note "offline: MongoDB is installed"
else
	run install -d -m 0755 /etc/apt/keyrings
	if [ ! -s /etc/apt/keyrings/mongodb-server-8.0.gpg ]; then
		run sh -c "curl -fsSL https://pgp.mongodb.com/server-8.0.asc | gpg --dearmor --yes -o /etc/apt/keyrings/mongodb-server-8.0.gpg"
		chmod 0644 /etc/apt/keyrings/mongodb-server-8.0.gpg
	fi
	mongo_list=/etc/apt/sources.list.d/mongodb-org-8.0.list
	mongo_src='deb [arch=amd64 signed-by=/etc/apt/keyrings/mongodb-server-8.0.gpg] https://repo.mongodb.org/apt/ubuntu noble/mongodb-org/8.0 multiverse'
	if [ "$(cat "$mongo_list" 2>/dev/null || true)" != "$mongo_src" ]; then
		printf '%s\n' "$mongo_src" >"$mongo_list"
	fi
	run apt_update
	run "${APT[@]}" install mongodb-org
fi

# EasyOpen5GS needs MongoDB from the start (subscribers live there).
run systemctl enable --now mongod.service
for _ in $(seq 1 30); do
	mongosh --quiet --eval 'db.runCommand({ ping: 1 }).ok' 2>/dev/null | grep -qx 1 && break
	sleep 1
done

# The core: Open5GS (the EasyCore-gOpen5GS fork, with the EasyIMS VoWiFi fixes),
# built on this host from the commit pinned in packaging/open5gs/source.env
# (ADR-0033); once per version, so a rerun takes seconds. A host on the old
# Open5GS Ubuntu packages is moved over (NFs restarted once). The NFs stay
# stopped and disabled until the core is deployed.
step "Building the core (Open5GS/EasyCore-gOpen5GS from source; the first time takes several minutes)"
run bash "$HERE/packaging/open5gs/install-open5gs.sh"
note "$(cat /var/lib/easyopen5gs/open5gs-version)"

# Dynamic routing (L3 mode: OSPF advertises one /32 per NF): FRR and its
# exporter, stopped until the core is deployed in L3 mode.
step "Installing FRR (L3 networking, off until set up)"
run bash "$HERE/packaging/frr/install-frr.sh"
step "Installing BIND (names the core's NFs, off until the core is deployed)"
run bash "$HERE/packaging/bind/install-bind.sh"

# ------------------------------------------------------------------- EasyOpen5GS

step "Installing EasyOpen5GS $(cat "$HERE/VERSION" 2>/dev/null || true)"
getent group easyopen5gs >/dev/null || run groupadd --system easyopen5gs
getent passwd easyopen5gs >/dev/null ||
	run useradd --system --gid easyopen5gs --home-dir /var/lib/easyopen5gs --shell /usr/sbin/nologin easyopen5gs
run install -m 0755 "$HERE"/bin/easyopen5gs-api "$HERE"/bin/easyopen5gs-agent "$HERE"/bin/easyopen5gsctl /usr/bin/
run install -m 0644 "$HERE"/packaging/systemd/*.service "$HERE"/packaging/systemd/*.timer /etc/systemd/system/
run install -d -m 0750 -o root -g easyopen5gs /etc/easyopen5gs
run install -d -m 0700 /etc/easyopen5gs/credentials
# The release keys a pushed release is verified against (docs/guides/upgrade.md): empty until one is put there.
run install -d -m 0755 -o root -g easyopen5gs /etc/easyopen5gs/release-keys.d
run install -d -m 0750 -o easyopen5gs -g easyopen5gs /var/lib/easyopen5gs
# Release jobs (root) once left state.json 0600; the API user must read it (EasyCore-HA v0.5.7 writes 0644).
if [ -f /var/lib/easyopen5gs/releases/state.json ]; then
	run chmod 0644 /var/lib/easyopen5gs/releases/state.json
fi
if [ -n "$ANSWERS" ]; then
	# The setup token hash and the owner preseed go where the (unprivileged) API
	# reads them; the answer file and cloud-init's copies are shredded.
	step "Leaving the preseeded setup token hash and owner preseed for the API"
	answers_install_secrets "$ANSWERS" /var/lib/easyopen5gs easyopen5gs:easyopen5gs || die "could not leave the preseeded secrets for the API"
	if [ "$KEEP_ANSWERS" -eq 1 ] && [ "$A_HAS_PRESEED" = 1 ]; then note "--keep-answers: the answer file (with the verifier) is kept: delete it yourself"; fi
fi
if [ ! -f "$CONF" ]; then
	sed "s|^\([[:space:]]*listen:\).*|\1 $listen|" "$HERE/packaging/etc/easyopen5gs.yaml" >"$CONF.new"
	chown root:easyopen5gs "$CONF.new" && chmod 0640 "$CONF.new" && mv "$CONF.new" "$CONF"
elif [ -n "$LISTEN" ]; then
	sed -i "s|^\([[:space:]]*listen:\).*|\1 $listen|" "$CONF"
fi
if [ ! -f /etc/easyopen5gs/credentials/easyopen5gs-kek.cred ]; then
	# The key that encrypts secrets in the database, sealed with
	# systemd-creds (to the TPM when there is one).
	kek=$(/usr/bin/easyopen5gsctl kek generate)
	printf %s "$kek" | systemd-creds encrypt --name=easyopen5gs-kek - /etc/easyopen5gs/credentials/easyopen5gs-kek.cred >>"$LOG" 2>&1 ||
		die "sealing the encryption key with systemd-creds failed (see $LOG)"
	unset kek
fi
chmod 0600 /etc/easyopen5gs/credentials/easyopen5gs-kek.cred
# Without a binlog entry: the database and its local account are created on
# each node by its own install. On the standby of an HA pair a logged write
# (root is not held back by read_only) is an errant GTID under this node's
# server_id, and the next replicated event stops replication (strict GTID
# mode): every upgrade of the standby ended in an archive and a re-seed.
run sh -c "mariadb --init-command='SET SESSION sql_log_bin=0' < '$HERE/packaging/sql/bootstrap.sql'"

# Monitoring (Prometheus, the exporters, Grafana and the dashboards) goes in
# before EasyOpen5GS (re)starts: it adds the easyopen5gs account to the
# grafana group, which the API needs to reach Grafana's socket.
step "Installing Prometheus and Grafana (dashboards)"
run bash "$HERE/packaging/observability/install-observability.sh"
run systemctl daemon-reload
run systemctl enable easyopen5gs-net-guard.service easyopen5gs-firewall.service easyopen5gs-ranblock.service easyopen5gs-agent.service easyopen5gs-api.service easyopen5gs-ha.service
run systemctl restart easyopen5gs-agent.service
run systemctl restart easyopen5gs-api.service
# The HA controller (only on a node of a pair: the unit's condition) keeps
# running through an upgrade unless its binary or unit changed.
if [ -f "$HA_NODE" ]; then
	if ! systemctl is-active --quiet easyopen5gs-ha.service; then
		run systemctl start easyopen5gs-ha.service
	elif [ "$(ha_fingerprint)" != "$HA_BEFORE" ]; then
		run systemctl restart easyopen5gs-ha.service
	else
		note "HA controller unchanged: left running"
	fi
	# The standby keeps its files rendered from the replicated data (the
	# service skips itself on the active node).
	run systemctl enable --now easyopen5gs-ha-render.timer
fi
# The speed test page runs the agent binary too, from a unit the agent writes
# when the Speed test card is applied: restart it if it runs, or it keeps
# serving the replaced build.
if systemctl is-active --quiet easyopen5gs-speedtest.service; then
	run systemctl restart easyopen5gs-speedtest.service
fi

# The iperf3 servers run the agent binary too (supervising iperf3 processes):
# restart them if they run, or they keep serving the replaced build.
if systemctl is-active --quiet easyopen5gs-iperf3.service; then
	run systemctl restart easyopen5gs-iperf3.service
fi

# ------------------------------------------------------------------- finish

step "Waiting for the web UI"
# A node of an HA pair may be the standby, whose API runs in standby mode and
# answers 503 on everything but the standby page, /healthz and /api/v1/ha/*:
# there /api/v1/ha/role (served in both modes, no sign-in) says it is up.
ready_path=/api/v1/setup/status
[ -f "$HA_NODE" ] && ready_path=/api/v1/ha/role
for _ in $(seq 1 60); do
	if curl -sk --max-time 2 -o /dev/null -w '%{http_code}' "https://$listen$ready_path" 2>/dev/null | grep -q '^200$'; then
		ready=1
		break
	fi
	sleep 1
done
[ "${ready:-0}" -eq 1 ] || die "the web UI did not come up: journalctl -u easyopen5gs-api -u easyopen5gs-agent"

# Lift the HA pair's maintenance mode (the controller may have restarted:
# wait for its socket).
if [ "$HA_MAINT" -eq 1 ]; then
	step "HA pair: leaving maintenance mode"
	for _ in $(seq 1 30); do
		[ -S "$HA_SOCK" ] && ha_maintenance false && { HA_MAINT=0; rm -f "$HA_MARK"; break; }
		sleep 1
	done
	[ "$HA_MAINT" -eq 0 ] || die "could not take the HA pair out of maintenance mode"
fi

echo
echo "${bold}EasyOpen5GS is installed.${reset}"
echo "  Web UI:  $url"
token=/var/lib/easyopen5gs/setup-token
if [ -e "$HA_NODE" ]; then
	# A node of an HA pair: its users are the pair's (replicated from the
	# active node), and a standby's setup token is stale. Never print it.
	echo "  This node is part of an HA pair: sign in with the pair's users."
elif [ -s /var/lib/easyopen5gs/setup-token.sha256 ]; then
	echo "  Setup token: preseeded by the answer file (only its hash is on this node)."
elif [ -s "$token" ]; then
	echo "  Setup token (enter it in the web UI to create the first administrator):"
	echo "           $(cat "$token")"
	echo "  It is also in $token and is removed once the administrator exists."
fi
echo "  The browser warns about the certificate until you trust the appliance CA:"
echo "  download it from System > Certificate after signing in."
echo "  Install log: $LOG"
if [ ! -e "$HA_NODE" ]; then
	echo "  Next: sign in and run Core > Setup (L2 or L3 networking, PLMN, the NF addresses)."
fi
