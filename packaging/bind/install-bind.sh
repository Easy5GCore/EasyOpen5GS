#!/usr/bin/env bash
# Installs BIND (bind9) from the Ubuntu archive, stopped and disabled: the
# core deployment writes its configuration (the core's TS 23.003 zones under
# /etc/bind/zones, listening on 127.0.0.1 only) and starts it before the
# NFs, which resolve their peers by name. Safe on upgrades: an installed
# BIND is left as it is.
# Usage (root): install-bind.sh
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
export DEBIAN_FRONTEND=noninteractive
APT=(apt-get -y -q -o DPkg::Lock::Timeout=900 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold --no-install-recommends)
pkgs=(bind9 bind9-utils bind9-dnsutils)

installed() { dpkg-query -W -f='${Status}' "$1" 2>/dev/null | grep -q '^install ok installed$'; }
newly=()
for p in "${pkgs[@]}"; do installed "$p" || newly+=("$p"); done
install -d -m 0755 /etc/bind/zones
if [ ${#newly[@]} -eq 0 ]; then
	echo "BIND is installed"
	exit 0
fi

# BIND must not start with the stock configuration (it would answer on
# every address and recurse for anyone until the deployment configures it).
policy=/usr/sbin/policy-rc.d
if [ ! -e "$policy" ]; then
	printf '#!/bin/sh\nexit 101\n' >"$policy" && chmod 0755 "$policy"
	trap 'rm -f "$policy"' EXIT
fi
apt_update
"${APT[@]}" install "${newly[@]}"
if [[ " ${newly[*]} " == *" bind9 "* ]]; then
	systemctl disable --now named.service 2>/dev/null || true
fi
install -d -m 0755 /etc/bind/zones
echo "BIND installed (stopped and disabled until the core deployment configures it)"
