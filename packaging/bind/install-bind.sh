#!/usr/bin/env bash
# Installs BIND (bind9) from the Ubuntu archive, stopped and disabled: the
# core deployment writes its configuration (the core's TS 23.003 zones under
# /etc/bind/zones, listening on 127.0.0.1 only) and starts it before the
# NFs, which resolve their peers by name. Safe on upgrades: an installed
# BIND is left as it is.
# Usage (root): install-bind.sh
set -euo pipefail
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
apt-get -q -o DPkg::Lock::Timeout=900 update
"${APT[@]}" install "${newly[@]}"
if [[ " ${newly[*]} " == *" bind9 "* ]]; then
	systemctl disable --now named.service 2>/dev/null || true
fi
install -d -m 0755 /etc/bind/zones
echo "BIND installed (stopped and disabled until the core deployment configures it)"
