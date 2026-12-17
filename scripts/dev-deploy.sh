#!/usr/bin/env bash
# Builds EasyOpen5GS and installs it on a development host over SSH.
# Usage: scripts/dev-deploy.sh [--no-web-build [--allow-stale-web]] user@host [ssh-key]
#   The web GUI (web/dist, embedded in easyopen5gs-api) is built first
#   (npm run build; npm ci when web/node_modules is missing).
#   --no-web-build     use web/dist as it is; refused when it is missing or
#                      older than a web source file (a stale web/dist once
#                      shipped a blank GUI)
#   --allow-stale-web  with --no-web-build: ship web/dist even then
# The remote user needs sudo. Development only: not the product installer
# (run packaging/install.sh once on the host first: it installs Open5GS,
# MongoDB, MariaDB and FRR, which this script does not).
set -euo pipefail
usage="usage: dev-deploy.sh [--no-web-build [--allow-stale-web]] user@host [ssh-key]"
build_web=1 allow_stale=0
while [ $# -gt 0 ]; do
	case $1 in
	--no-web-build) build_web=0 ;;
	--allow-stale-web) allow_stale=1 ;;
	--help | -h) echo "$usage"; exit 0 ;;
	-*) echo "dev-deploy.sh: unknown option $1" >&2; echo "$usage" >&2; exit 2 ;;
	*) break ;;
	esac
	shift
done
target=${1:?$usage}
key=${2:-}
ssh_opts=(-o BatchMode=yes -o StrictHostKeyChecking=accept-new)
[ -n "$key" ] && ssh_opts+=(-i "$key")
cd "$(dirname "$0")/.."
if [ "$build_web" = 1 ]; then
	echo "building the web GUI (web/dist)" >&2
	(cd web && { [ -d node_modules ] || npm ci --no-audit --no-fund >/dev/null; } && npm run build >/dev/null)
else
	# The GUI's inputs: anything newer than the built index.html makes it stale.
	stale=""
	if [ ! -f web/dist/index.html ]; then
		stale="web/dist/index.html is missing"
	else
		newer=$(find web/src web/public web/index.html web/package.json web/package-lock.json web/vite.config.ts \
			web/tsconfig.json web/docs-meta-plugin.ts -type f -newer web/dist/index.html -print -quit 2>/dev/null || true)
		[ -n "$newer" ] && stale="web/dist is older than $newer"
	fi
	if [ -n "$stale" ]; then
		if [ "$allow_stale" = 1 ]; then
			echo "dev-deploy.sh: warning: $stale; shipping it anyway (--allow-stale-web)" >&2
		else
			echo "dev-deploy.sh: $stale. Run without --no-web-build (or npm run build in web/), or add --allow-stale-web" >&2
			exit 1
		fi
	fi
fi
make go >/dev/null
stage=$(mktemp -d); out=$(mktemp -d)
trap 'rm -rf "$stage" "$out"' EXIT
cp bin/easyopen5gs-api bin/easyopen5gs-agent bin/easyopen5gsctl packaging/frr/install-frr.sh packaging/coredump/setup-coredump.sh "$stage/"
cp packaging/systemd/*.service packaging/etc/easyopen5gs.yaml packaging/sql/bootstrap.sql "$stage/"
tar -C "$stage" -czf "$out/bundle.tgz" .
scp "${ssh_opts[@]}" -q "$out/bundle.tgz" "$target:/tmp/easyopen5gs-bundle.tgz"
ssh "${ssh_opts[@]}" "$target" 'bash -s' <<'REMOTE'
set -euo pipefail
d=$(mktemp -d); tar -C "$d" -xzf /tmp/easyopen5gs-bundle.tgz; rm -f /tmp/easyopen5gs-bundle.tgz
sudo install -m 0755 "$d"/easyopen5gs-api "$d"/easyopen5gs-agent "$d"/easyopen5gsctl /usr/bin/
sudo install -m 0644 "$d"/easyopen5gs-api.service "$d"/easyopen5gs-agent.service "$d"/easyopen5gs-net-guard.service "$d"/easyopen5gs-firewall.service /etc/systemd/system/
getent group easyopen5gs >/dev/null || sudo groupadd --system easyopen5gs
getent passwd easyopen5gs >/dev/null || sudo useradd --system --gid easyopen5gs --home-dir /var/lib/easyopen5gs --shell /usr/sbin/nologin easyopen5gs
sudo install -d -m 0750 -o root -g easyopen5gs /etc/easyopen5gs
sudo install -d -m 0700 /etc/easyopen5gs/credentials
sudo test -f /etc/easyopen5gs/easyopen5gs.yaml || sudo install -m 0640 -g easyopen5gs "$d"/easyopen5gs.yaml /etc/easyopen5gs/
if ! sudo test -f /etc/easyopen5gs/credentials/easyopen5gs-kek.cred; then
  printf %s "$(/usr/bin/easyopen5gsctl kek generate)" | sudo systemd-creds encrypt --name=easyopen5gs-kek - /etc/easyopen5gs/credentials/easyopen5gs-kek.cred
fi
sudo chmod 600 /etc/easyopen5gs/credentials/easyopen5gs-kek.cred
sudo mariadb < "$d"/bootstrap.sql
sudo bash "$d"/setup-coredump.sh
sudo bash "$d"/install-frr.sh
rm -rf "$d"
sudo systemctl daemon-reload
sudo systemctl enable easyopen5gs-net-guard.service easyopen5gs-firewall.service
sudo systemctl enable --now easyopen5gs-agent.service
sudo systemctl restart easyopen5gs-agent.service
sudo systemctl enable easyopen5gs-api.service
sudo systemctl restart easyopen5gs-api.service
sleep 2
systemctl --no-pager --lines=0 status easyopen5gs-agent.service easyopen5gs-api.service | grep -E 'Loaded|Active'
REMOTE
