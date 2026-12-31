#!/usr/bin/env bash
# Builds EasyOpen5GS's core (Open5GS; today the EasyCore-gOpen5GS fork) on this host
# from the one pinned source (source.env), with the distribution profile
# (profiles/<name>.env) and any hotfixes in patches/, and installs it:
#   - the build under /usr/lib/easyopen5gs/open5gs-builds/<id>, made active by
#     switching the /usr/lib/easyopen5gs/open5gs link (the previous build is
#     kept for a rollback);
#   - our systemd units (open5gs-<nf>d.service, easyopen5gs-dns-ready,
#     easyopen5gs-mongo-ready), /usr/bin/open5gs-<nf>d links, the open5gs
#     account, /var/log/open5gs and its logrotate file, /var/lib/open5gs;
#   - per-host TLS certificates for freeDiameter, only where none exist, and
#     /etc/open5gs/hnet for the SUCI keys the agent generates (the packages'
#     sample keys no configuration names are removed: hnet-samples.sh);
#   - the build stamp, /var/lib/easyopen5gs/open5gs-build.
# Run as root by install.sh; why and how: README.md here, ADR-0033.
#
#   install-open5gs.sh [--test] [--force] [--export DIR] [--print-id]
#     --test   also run the source's quick test suite (profile TEST_SUITES)
#     --force  rebuild even when the installed build matches the inputs
#     --export DIR  build (nothing is activated, nothing restarted) and write
#              DIR/<build id>.tar.gz, .sha256 and .pkgs: the prebuilt core that
#              "make dist OFFLINE=1" puts in a release. Run it on a builder of
#              the same Ubuntu release as the nodes.
#
# A release pushed to a node (install.sh --upgrade --offline) carries that
# bundle in packaging/open5gs/prebuilt (EASY_PREBUILT_DIR). When the bundle's
# build id matches this source, profile and patches, it is unpacked instead of
# building (no GitHub); with EASY_OFFLINE=1 and no matching bundle the script
# stops rather than reaching for the network.
#
# Nothing is rebuilt when the installed build matches source.env, the profile
# and patches/ (and its files their checksums). Build dependencies are
# installed for the build and those this run added are removed after it; the
# libraries the daemons link are kept. A host on the Open5GS Ubuntu packages
# (ppa:open5gs/latest) is moved over without stopping its NFs for the build:
# the packages are removed with their services left running and their
# configuration kept, then each NF that was running is restarted once.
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

here=$(cd "$(dirname "$0")" && pwd)
# Bump when the build steps change in a way that needs a rebuild.
BUILD_SCHEMA=1
# EasyOpen5GS's install root: meson --prefix, and what the units, the
# configuration (freeDiameter extensions) and the agent use.
ROOT=/usr/lib/easyopen5gs/open5gs
BUILDS=/usr/lib/easyopen5gs/open5gs-builds
HELPERS=/usr/lib/easyopen5gs
STATE=/var/lib/easyopen5gs
STAMP=$STATE/open5gs-build
WORK=$STATE/build/open5gs
LOG=$WORK/build.log
# The NFs EasyOpen5GS manages (no SEPP, no EIR).
NFS="nrf scp amf smf upf ausf udm udr pcf nssf bsf mme sgwc sgwu hss pcrf"
export DEBIAN_FRONTEND=noninteractive
APT=(apt-get -y -q -o DPkg::Lock::Timeout=900 --no-install-recommends)

say() { echo "core build: $*"; }
die() {
	echo "core build: $*" >&2
	exit 1
}

TEST=0
FORCE=0
EXPORT=""
PRINT_ID=0
while [ $# -gt 0 ]; do
	case "$1" in
	--test) TEST=1 ;;
	--force) FORCE=1 ;;
	--print-id) PRINT_ID=1 ;;
	--export) EXPORT="${2:?--export needs a directory}"; shift ;;
	*) die "unknown option $1 (--test, --force, --export DIR, --print-id)" ;;
	esac
	shift
done

[ "$PRINT_ID" -eq 1 ] || [ "$(id -u)" -eq 0 ] || die "run as root"
# Creates a directory that does not exist; never changes one that does.
mkdir_new() { # mode owner:group dir...
	local mode=$1 og=$2 d
	shift 2
	for d in "$@"; do
		[ -d "$d" ] || install -d -m "$mode" -o "${og%%:*}" -g "${og#*:}" "$d"
	done
}
if [ "$PRINT_ID" -eq 0 ]; then
	mkdir_new 0750 root:root "$STATE"
	exec 9>/run/easyopen5gs-core-build.lock
	flock -n 9 || die "another core build is running"
fi

# ------------------------------------------------------------- source, profile

# shellcheck source=source.env
. "$here/source.env"
: "${SOURCE_NAME:?source.env: SOURCE_NAME}" "${SOURCE_REPO:?source.env: SOURCE_REPO}" "${PROFILE:?source.env: PROFILE}"
[[ "${SOURCE_REF:-}" =~ ^[0-9a-f]{40}$ ]] || die "source.env: SOURCE_REF must be a full 40-character commit sha"
profile=$here/profiles/$PROFILE.env
[ -f "$profile" ] || die "no distribution profile $profile"
# shellcheck source=profiles/easycore.env
. "$profile"
: "${NF_BINARY_FORMAT:?profile: NF_BINARY_FORMAT}" "${BINDIR:?profile: BINDIR}" "${LIBDIR:?profile: LIBDIR}" "${FD_EXT_DIR:?profile: FD_EXT_DIR}"
: "${STOCK_CONFIG_DIR:?profile: STOCK_CONFIG_DIR}" "${STOCK_FD_CONFIG_DIR:?profile: STOCK_FD_CONFIG_DIR}"
case "$NF_BINARY_FORMAT" in *%s*) ;; *) die "profile: NF_BINARY_FORMAT needs %s" ;; esac

inputs=$( (cd "$here" && echo "schema=$BUILD_SCHEMA" && sha256sum source.env "profiles/$PROFILE.env" &&
	find patches -maxdepth 1 -type f -name '*.patch' | LC_ALL=C sort | xargs -r sha256sum) | sha256sum | cut -c1-16)
build_id=${SOURCE_REF:0:12}-${inputs:0:8}
target=$BUILDS/$build_id
short=${SOURCE_REF:0:12}
# --print-id: the build id this source, profile and patches make (what "make dist
# OFFLINE=1" looks for in the prebuilt directory); changes nothing.
if [ "$PRINT_ID" -eq 1 ]; then
	echo "$build_id"
	exit 0
fi

# What ran before this run changed anything: restored and restarted after.
declare -A was_enabled was_active
for nf in $NFS; do
	was_enabled[$nf]=$(systemctl is-enabled "open5gs-${nf}d.service" 2>/dev/null || true)
	was_active[$nf]=$(systemctl is-active "open5gs-${nf}d.service" 2>/dev/null || true)
done
mapfile -t ppa_pkgs < <(dpkg-query -W -f='${db:Status-Abbrev} ${Package}\n' 'open5gs*' 2>/dev/null | awk '$1 ~ /^.i/ {print $2}')

build_ok() { # the build in $1 is complete and unmodified
	[ -f "$1/BUILD_INFO" ] && grep -qx "inputs=$inputs" "$1/BUILD_INFO" &&
		(cd "$1" && sed -n 's/^\([0-9a-f]\{64\}  .*\)$/\1/p' BUILD_INFO | sha256sum -c --quiet) >/dev/null 2>&1
}

# ------------------------------------------------------------------- build

before_pkgs=""
keep_pkgs=""
purge_build_deps() {
	[ -n "$before_pkgs" ] || return 0
	local added
	# shellcheck disable=SC2086
	added=$(LC_ALL=C comm -13 <(echo "$before_pkgs") <(dpkg-query -W -f='${db:Status-Abbrev} ${Package}\n' | awk '$1 ~ /^.i/ {print $2}' | LC_ALL=C sort) |
		grep -vxF -f <(printf '%s\n' $keep_pkgs) | tr '\n' ' ' || true)
	before_pkgs=""
	if [ -n "${added// /}" ]; then
		# shellcheck disable=SC2086
		"${APT[@]}" purge $added >>"$LOG" 2>&1 || echo "core build: could not remove the build dependencies: $added" >&2
		# and their downloaded .debs (apt-get keeps them in its cache).
		local pkg
		for pkg in $added; do rm -f /var/cache/apt/archives/"${pkg%%:*}"_*.deb; done
	fi
}

# The Ubuntu packages that hold the shared libraries the daemons in $1 link
# (outside the build itself).
runtime_packages() {
	local f
	for f in "$1/bin"/open5gs-*d; do ldd "$f"; done 2>/dev/null |
		awk '$2 == "=>" && $3 ~ /^\// {print $3}' | grep -v "^$ROOT/" | sort -u |
		while read -r lib; do
			dpkg -S "$(readlink -f "$lib")" 2>/dev/null || dpkg -S "$lib" 2>/dev/null || true
		done | sed 's/:.*//; s/,.*//' | sort -u | tr '\n' ' '
}

build() {
	local t0 jobs mem_mb pin name sha wrap url dir p n version secs mirror sources
	t0=$(date +%s)
	say "building $SOURCE_NAME $short (profile $PROFILE): this takes a while"
	rm -rf -- "$WORK" && install -d -m 0700 "$WORK" && : >"$LOG"
	free_mb=$(df -P -BM "$STATE" | awk 'NR==2 {gsub("M","",$4); print $4}')
	[ "$free_mb" -ge 4000 ] || die "the build needs 4 GB free in $STATE; there are ${free_mb} MB"

	before_pkgs=$(dpkg-query -W -f='${db:Status-Abbrev} ${Package}\n' | awk '$1 ~ /^.i/ {print $2}' | LC_ALL=C sort)
	trap purge_build_deps EXIT
	"${APT[@]}" install "${BUILD_DEPS[@]}" >>"$LOG" 2>&1 ||
		{ apt_update >>"$LOG" 2>&1 && "${APT[@]}" install "${BUILD_DEPS[@]}" >>"$LOG" 2>&1; } ||
		die "installing the build dependencies failed (see $LOG)"

	# Exactly the pinned commit, checked after the fetch.
	git init -q "$WORK/src"
	git -C "$WORK/src" fetch -q --depth 1 "$SOURCE_REPO" "$SOURCE_REF" >>"$LOG" 2>&1 ||
		die "fetching $short from $SOURCE_REPO failed (see $LOG)"
	git -C "$WORK/src" -c advice.detachedHead=false checkout -q FETCH_HEAD
	[ "$(git -C "$WORK/src" rev-parse HEAD)" = "$SOURCE_REF" ] || die "the fetched commit is not $SOURCE_REF"

	# Subprojects at their pinned commits; meson must not download anything. They come
	# from the Easy5GCore mirrors in mirrors.env (transport only: the commit is checked).
	# shellcheck source=mirrors.env
	[ -f "$here/mirrors.env" ] && . "$here/mirrors.env"
	sources=()
	for pin in "${SUBPROJECTS[@]}"; do
		name=${pin%%=*} sha=${pin#*=}
		wrap=$WORK/src/subprojects/$name.wrap
		[ -f "$wrap" ] || die "the source has no subprojects/$name.wrap"
		url=$(sed -n 's/^[[:space:]]*url[[:space:]]*=[[:space:]]*//p' "$wrap" | head -n1)
		mirror=SUBPROJECT_URL_${name//-/_}
		[ -n "${!mirror:-}" ] && url=${!mirror}
		sources+=("$name=$url")
		dir=$(sed -n 's/^[[:space:]]*directory[[:space:]]*=[[:space:]]*//p' "$wrap" | head -n1)
		dir=$WORK/src/subprojects/${dir:-$name}
		git init -q "$dir"
		git -C "$dir" fetch -q --depth 1 "$url" "$sha" >>"$LOG" 2>&1 || die "fetching $name $sha failed (see $LOG)"
		git -C "$dir" -c advice.detachedHead=false checkout -q FETCH_HEAD
		[ "$(git -C "$dir" rev-parse HEAD)" = "$sha" ] || die "$name: the fetched commit is not $sha"
	done

	# Hotfixes on top of the pin. One the source already carries is skipped.
	applied=()
	for p in "$here"/patches/*.patch; do
		[ -e "$p" ] || continue
		n=$(basename "$p")
		if git -C "$WORK/src" apply --check "$p" 2>>"$LOG"; then
			git -C "$WORK/src" apply "$p"
			applied+=("$n")
			say "patch $n applied"
		elif git -C "$WORK/src" apply --reverse --check "$p" 2>/dev/null; then
			say "patch $n is already in the source: skipped"
		else
			die "patch $n does not apply to $short (see $LOG)"
		fi
	done

	# Release build; about 1.2 GB of memory per compile job at the peak.
	mem_mb=$(awk '/^MemAvailable:/ {print int($2/1024)}' /proc/meminfo)
	jobs=$(nproc)
	[ $((mem_mb / 1200)) -lt "$jobs" ] && jobs=$((mem_mb / 1200))
	[ "$jobs" -ge 1 ] || jobs=1
	meson setup "$WORK/build" "$WORK/src" --buildtype=release --prefix="$ROOT" \
		--bindir="$BINDIR" --libdir="$LIBDIR" --sysconfdir=/etc --localstatedir=/var \
		--wrap-mode=nodownload "${MESON_OPTIONS[@]}" >>"$LOG" 2>&1 || die "meson setup failed (see $LOG)"
	ninja -C "$WORK/build" -j "$jobs" >>"$LOG" 2>&1 || die "the build failed (see $LOG)"
	if [ "$TEST" -eq 1 ] && [ "${#TEST_SUITES[@]}" -gt 0 ]; then
		local s args=()
		for s in "${TEST_SUITES[@]}"; do args+=(--suite "$s"); done
		if meson test -C "$WORK/build" --no-rebuild --print-errorlogs "${args[@]}" >>"$LOG" 2>&1; then
			say "tests ($(grep -E '^Ok:' "$LOG" | tail -n1 | tr -s ' ')): passed"
		else
			die "tests failed: $(grep -E '^(Ok|Fail|Timeout):' "$LOG" | tail -n3 | tr -s ' ' | tr '\n' ' ')(see $LOG)"
		fi
	fi
	DESTDIR="$WORK/stage" meson install -C "$WORK/build" --no-rebuild --strip >>"$LOG" 2>&1 ||
		die "meson install failed (see $LOG)"
	version=$(meson introspect --projectinfo "$WORK/build" | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["version"])')

	# The build's tree, with EasyOpen5GS's stable names.
	local new=$BUILDS/.new-$build_id real
	install -d -m 0755 "$BUILDS"
	rm -rf -- "$new"
	[ -d "$WORK/stage$ROOT/$BINDIR" ] || die "the staged install has no $ROOT/$BINDIR"
	cp -a "$WORK/stage$ROOT" "$new"
	install -d -m 0755 "$new/bin" "$new/lib"
	for nf in $NFS; do
		# shellcheck disable=SC2059
		real=$(printf "$NF_BINARY_FORMAT" "$nf")
		[ -x "$new/$BINDIR/$real" ] || die "the build has no $BINDIR/$real"
		[ "$BINDIR/$real" = "bin/open5gs-${nf}d" ] || ln -sfn "../$BINDIR/$real" "$new/bin/open5gs-${nf}d"
	done
	[ -n "$(ls "$new/$FD_EXT_DIR"/*.fdx 2>/dev/null)" ] || die "the build has no freeDiameter extensions in $FD_EXT_DIR"
	[ "$FD_EXT_DIR" = lib/freeDiameter ] || ln -sfn "../$FD_EXT_DIR" "$new/lib/freeDiameter"
	install -d -m 0755 "$new/share/easyopen5gs/stock/open5gs" "$new/share/easyopen5gs/stock/freeDiameter"
	cp "$WORK/stage/$STOCK_CONFIG_DIR"/*.yaml "$new/share/easyopen5gs/stock/open5gs/" 2>/dev/null || true
	cp "$WORK/stage/$STOCK_FD_CONFIG_DIR"/*.conf "$new/share/easyopen5gs/stock/freeDiameter/" 2>/dev/null || true

	# The fixes EasyOpen5GS depends on must be in the daemons.
	local chk
	for chk in "${REQUIRED_STRINGS[@]}"; do
		grep -qaF -- "${chk#*|}" "$new/bin/open5gs-${chk%%|*}d" ||
			die "open5gs-${chk%%|*}d lacks \"${chk#*|}\": the source misses a fix EasyOpen5GS needs"
	done

	secs=$(($(date +%s) - t0))
	(cd "$new" && find . -type f | LC_ALL=C sort | sed 's#^\./##' | xargs sha256sum) >"$WORK/sums"
	{
		echo "source_name=$SOURCE_NAME"
		echo "source_repo=$SOURCE_REPO"
		echo "source_ref=$SOURCE_REF"
		echo "version=$version"
		echo "profile=$PROFILE"
		echo "build_id=$build_id"
		echo "inputs=$inputs"
		echo "subprojects=${SUBPROJECTS[*]}"
		echo "subproject_sources=${sources[*]}"
		echo "patches=${applied[*]}"
		echo "built=$(date -u +%FT%TZ)"
		echo "build_seconds=$secs"
		cat "$WORK/sums"
	} >"$new/BUILD_INFO"
	chmod -R u=rwX,go=rX "$new"
	rm -rf -- "$target"
	mv "$new" "$target"
	gzip -c "$LOG" >"$target/build.log.gz"
	say "built $SOURCE_NAME $version @ $short in $((secs / 60))m$((secs % 60))s ($(du -sh "$target" | cut -f1))"
}

# use_prebuilt unpacks the release's prebuilt core for this build id, checks it
# the way build_ok does, and installs the Ubuntu packages its libraries need.
use_prebuilt() {
	local dir=${EASY_PREBUILT_DIR:-} tgz sum new pkgs
	tgz=$dir/$build_id.tar.gz
	[ -n "$dir" ] && [ -f "$tgz" ] || return 1
	if [ -f "$tgz.sha256" ]; then
		(cd "$dir" && sha256sum -c --quiet "$build_id.tar.gz.sha256") >/dev/null 2>&1 || die "the prebuilt core $build_id.tar.gz does not match its sha256"
	fi
	say "unpacking the prebuilt core $build_id (no build, no download)"
	new=$BUILDS/.new-$build_id
	install -d -m 0755 "$BUILDS"
	rm -rf -- "$new" "$BUILDS/.unpack-$build_id"
	install -d -m 0755 "$BUILDS/.unpack-$build_id"
	tar -C "$BUILDS/.unpack-$build_id" --no-same-owner -xzf "$tgz" || die "unpacking $tgz failed"
	[ -d "$BUILDS/.unpack-$build_id/$build_id" ] || die "$tgz does not hold $build_id"
	mv "$BUILDS/.unpack-$build_id/$build_id" "$new"
	rm -rf -- "$BUILDS/.unpack-$build_id" "$target"
	mv "$new" "$target"
	build_ok "$target" || { rm -rf -- "$target"; die "the prebuilt core $build_id does not match its checksums or this source's inputs"; }
	pkgs=$dir/$build_id.pkgs
	if [ -s "$pkgs" ]; then
		sum=$(tr -s ' \n' ' ' <"$pkgs")
		# shellcheck disable=SC2086
		"${APT[@]}" install $sum >>"$STATE/open5gs-prebuilt.log" 2>&1 || die "installing the libraries the prebuilt core needs failed (see $STATE/open5gs-prebuilt.log): $sum"
	fi
	return 0
}

if [ "$FORCE" -eq 0 ] && build_ok "$target"; then
	say "$SOURCE_NAME @ $short is built ($build_id)"
elif [ "$FORCE" -eq 0 ] && [ -z "$EXPORT" ] && use_prebuilt; then
	built=1
elif [ "${EASY_OFFLINE:-0}" = 1 ] && [ -z "$EXPORT" ]; then
	die "offline: this release has no prebuilt core for $build_id (source $short); build the release with OFFLINE=1 (packaging/open5gs/README.md, Prebuilt core)"
else
	build
	built=1
fi

# --export: the build is the product; write it out and stop before anything is
# activated or restarted.
if [ -n "$EXPORT" ]; then
	install -d -m 0755 "$EXPORT"
	tar -C "$BUILDS" -czf "$EXPORT/$build_id.tar.gz" "$build_id"
	(cd "$EXPORT" && sha256sum "$build_id.tar.gz" >"$build_id.tar.gz.sha256")
	runtime_packages "$target" | tr ' ' '\n' | sed '/^$/d' >"$EXPORT/$build_id.pkgs"
	rm -rf -- "$WORK"
	say "exported $build_id to $EXPORT ($(du -sh "$EXPORT/$build_id.tar.gz" | cut -f1))"
	exit 0
fi

# ------------------------------------------------------------ activate

prev=$(readlink "$ROOT" 2>/dev/null || true)
switched=0
# A forced rebuild of the active build replaced its files: restart too.
[ "$FORCE" -eq 1 ] && [ "${built:-0}" -eq 1 ] && [ "$prev" = "$target" ] && switched=1
if [ "$prev" != "$target" ]; then
	[ ! -e "$ROOT" ] || [ -L "$ROOT" ] || die "$ROOT exists and is not a link"
	ln -sfn "$target" "$ROOT.new" && mv -Tf "$ROOT.new" "$ROOT"
	switched=1
fi

# Every daemon must load its libraries, ours from the build (DT_RPATH).
check_libs() {
	local f out bad=""
	for f in "$ROOT/bin"/open5gs-*d; do
		out=$(ldd "$f" 2>&1) || { bad="$bad $(basename "$f")"; continue; }
		if grep -q 'not found' <<<"$out" ||
			awk '$2 == "=>" {print $1, $3}' <<<"$out" | grep -E '^lib(ogs[a-z0-9-]*|fdcore|fdproto|prom)\.so' | grep -vq " $ROOT/"; then
			bad="$bad $(basename "$f")"
		fi
	done
	[ -z "$bad" ] || { echo "$bad"; return 1; }
}
rollback_link() {
	if [ "$switched" -eq 1 ] && [ -n "$prev" ]; then
		ln -sfn "$prev" "$ROOT.new" && mv -Tf "$ROOT.new" "$ROOT"
	fi
}
if ! bad=$(check_libs); then
	rollback_link
	die "libraries do not resolve for:$bad"
fi
# The libraries the daemons link stay installed as wanted packages (not
# removable as unused dependencies of the build or of the Ubuntu packages).
keep_pkgs=$(runtime_packages "$ROOT")
# shellcheck disable=SC2086
[ -z "$keep_pkgs" ] || apt-mark manual $keep_pkgs >/dev/null 2>&1
if [ -n "$before_pkgs" ]; then
	purge_build_deps
	trap - EXIT
	if ! bad=$(check_libs); then
		rollback_link
		die "libraries do not resolve after removing the build dependencies:$bad"
	fi
fi

# ---------------------------------------------------------- host set-up

getent group open5gs >/dev/null || groupadd --system open5gs
getent passwd open5gs >/dev/null ||
	useradd --system --gid open5gs --home-dir /var/run/open5gs --no-create-home --shell /usr/sbin/nologin open5gs
mkdir_new 0755 open5gs:open5gs /var/log/open5gs
# The GTP-C restart counters (MME, SGW-C, SMF: <nf>-gtpc-restart-counter):
# without the directory each start logs an error and counts from its start
# time instead.
mkdir_new 0750 open5gs:open5gs /var/lib/open5gs
mkdir_new 0755 root:root /etc/open5gs /etc/freeDiameter /etc/open5gs/tls /etc/open5gs/hnet

# TLS for freeDiameter, which requires a certificate whose owner is the NF's
# Diameter Identity. The core CA (ca.key, root only) is made here, once; the
# core deployment issues each Diameter NF's certificate for its Identity
# (/usr/lib/easyopen5gs/diameter-cert). Until then every NF has one for
# <nf>.localdomain. A host from the Ubuntu packages has their public sample
# CA, without its key: it gets its own CA, and its NF certificates are issued
# again under the same names.
tls=/etc/open5gs/tls
if [ ! -s "$tls/ca.key" ]; then
	tmp=$(mktemp -d)
	openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj "/CN=EasyOpen5GS core CA $(hostname -s)" \
		-keyout "$tmp/ca.key" -out "$tmp/ca.crt" >/dev/null 2>&1 || die "generating the TLS CA failed"
	install -m 0600 "$tmp/ca.key" "$tls/ca.key.new" && install -m 0644 "$tmp/ca.crt" "$tls/ca.crt.new"
	mv "$tls/ca.key.new" "$tls/ca.key" && mv "$tls/ca.crt.new" "$tls/ca.crt"
	rm -rf -- "$tmp"
	say "generated the core TLS CA in $tls"
fi
for nf in $NFS; do
	if [ ! -s "$tls/$nf.key" ] || ! openssl verify -CAfile "$tls/ca.crt" "$tls/$nf.crt" >/dev/null 2>&1; then
		cn=$(openssl x509 -in "$tls/$nf.crt" -noout -subject -nameopt multiline 2>/dev/null | sed -n 's/^ *commonName *= *//p' || true)
		"$here/diameter-cert" "$nf" "${cn:-$nf.localdomain}" >/dev/null 2>&1 ||
			"$here/diameter-cert" "$nf" "$nf.localdomain" >/dev/null || die "issuing the $nf certificate failed"
	fi
done
# SUCI home network keys: EasyOpen5GS's agent generates them at deploy
# (/etc/open5gs/hnet/eo5gs-hnet-<id>-*.key); the directory is ours.
chown root:open5gs /etc/open5gs/hnet && chmod 0750 /etc/open5gs/hnet
# The packages' sample keys left there (their private halves are public) go,
# unless a configuration still names one (hnet-samples.sh).
# shellcheck source=hnet-samples.sh
. "$here/hnet-samples.sh"
remove_hnet_samples /etc/open5gs/hnet /etc/open5gs

# The build's stock configuration, for reference next to what EasyOpen5GS
# renders.
for pair in open5gs:/etc/open5gs/pkg-default freeDiameter:/etc/freeDiameter/pkg-default; do
	src=$ROOT/share/easyopen5gs/stock/${pair%%:*} dst=${pair#*:}
	if [ "$switched" -eq 1 ] || [ -z "$(ls -A "$dst" 2>/dev/null)" ]; then
		rm -rf -- "$dst.new" && cp -a "$src" "$dst.new" && rm -rf -- "$dst" && mv "$dst.new" "$dst"
	fi
done

# Units and their helpers.
units_changed=0
install -d -m 0755 "$HELPERS"
for h in dns-ready mongo-ready diameter-cert; do
	cmp -s "$here/$h" "$HELPERS/$h" || install -m 0755 "$here/$h" "$HELPERS/$h"
done
for f in "$here"/systemd/*.service; do
	dst=/etc/systemd/system/$(basename "$f")
	cmp -s "$f" "$dst" || { install -m 0644 "$f" "$dst" && units_changed=1; }
done
for nf in $NFS; do
	var=UNIT_DROPIN_$nf
	dir=/etc/systemd/system/open5gs-${nf}d.service.d
	if [ -n "${!var:-}" ]; then
		install -d -m 0755 "$dir"
		if [ "$(cat "$dir/50-core-build.conf" 2>/dev/null)" != "${!var}" ]; then
			printf '%s\n' "${!var}" >"$dir/50-core-build.conf" && units_changed=1
		fi
	elif [ -e "$dir/50-core-build.conf" ]; then
		rm -f "$dir/50-core-build.conf" && units_changed=1
	fi
done
cat >/etc/logrotate.d/open5gs.new <<EOF
# EasyOpen5GS (packaging/open5gs/install-open5gs.sh). SIGHUP (reload) makes
# an Open5GS daemon reopen its log file.
/var/log/open5gs/*.log {
    daily
    sharedscripts
    missingok
    compress
    rotate 14
    create 640 open5gs open5gs

    postrotate
        for i in $NFS; do
            if systemctl --quiet is-active open5gs-\${i}d; then
                systemctl reload open5gs-\${i}d
            fi
        done
    endscript
}
EOF
mv /etc/logrotate.d/open5gs.new /etc/logrotate.d/open5gs
systemctl daemon-reload

# From the Open5GS Ubuntu packages: removed, not purged (a purge deletes the
# configuration, the logs and the TUN device), with their services left
# running (policy-rc.d), so the NFs run the old binaries until the restart
# below. The PPA goes too: Open5GS is no longer installed from it.
migrated=0
if [ "${#ppa_pkgs[@]}" -gt 0 ]; then
	say "removing the Open5GS Ubuntu packages (${#ppa_pkgs[@]}); configuration and running NFs are kept"
	policy=/usr/sbin/policy-rc.d
	own_policy=0
	if [ ! -e "$policy" ]; then
		printf '#!/bin/sh\nexit 101\n' >"$policy" && chmod 0755 "$policy" && own_policy=1
	fi
	apt-mark unhold "${ppa_pkgs[@]}" >/dev/null 2>&1 || true
	if ! "${APT[@]}" --allow-change-held-packages remove "${ppa_pkgs[@]}" >>"$STATE/open5gs-migration.log" 2>&1; then
		[ "$own_policy" -eq 0 ] || rm -f "$policy"
		die "removing the Open5GS packages failed (see $STATE/open5gs-migration.log)"
	fi
	[ "$own_policy" -eq 0 ] || rm -f "$policy"
	rm -f /etc/apt/sources.list.d/open5gs-ubuntu-latest-*.sources /etc/apt/sources.list.d/open5gs-ubuntu-latest-*.list \
		/etc/apt/trusted.gpg.d/open5gs-ubuntu-latest.gpg
	migrated=1
	# Configuration rendered for the packages names their freeDiameter
	# extension directory: a link keeps it working until EasyOpen5GS renders
	# the core again (with the build's directory).
	old_fd=/usr/lib/x86_64-linux-gnu/freeDiameter
	[ -e "$old_fd" ] || [ -L "$old_fd" ] || ln -s "$ROOT/lib/freeDiameter" "$old_fd"
	# Our units again, in case a package script touched them.
	for f in "$here"/systemd/*.service; do
		cmp -s "$f" "/etc/systemd/system/$(basename "$f")" || install -m 0644 "$f" "/etc/systemd/system/$(basename "$f")"
	done
	systemctl daemon-reload
fi

# open5gs-<nf>d on the PATH (not over a file that is not ours).
for nf in $NFS; do
	l=/usr/bin/open5gs-${nf}d
	if [ -L "$l" ] || [ ! -e "$l" ]; then
		[ "$(readlink "$l" 2>/dev/null)" = "$ROOT/bin/open5gs-${nf}d" ] || ln -sfn "$ROOT/bin/open5gs-${nf}d" "$l"
	fi
done

# The build stamp (the web UI shows it) names the active build.

{
	sed -n '/^[a-z_]*=/p' "$ROOT/BUILD_INFO"
	echo "prefix=$ROOT"
	echo "bin_dir=$ROOT/bin"
	echo "fd_ext_dir=$ROOT/lib/freeDiameter"
} >"$STAMP.new"
chmod 0644 "$STAMP.new" && mv "$STAMP.new" "$STAMP"
version=$(sed -n 's/^version=//p' "$STAMP")
printf '%s %s @ %s\n' "$SOURCE_NAME" "$version" "$short" >"$STATE/open5gs-version.new"
chmod 0644 "$STATE/open5gs-version.new" && mv "$STATE/open5gs-version.new" "$STATE/open5gs-version"

# Units of the fork under its old name (globex5gs-<nf>d.service, from the fork's
# own packages or a hand install) would hold the same ports as open5gs-<nf>d:
# stop and disable them before the NFs restart on this build. Their files and
# /etc/globex5gs stay where they are (EasyOpen5GS never read them), and each is
# logged, so nothing is lost; it is a no-op on a host that never had them.
legacy=$(systemctl list-unit-files --no-legend 'globex5gs-*.service' 2>/dev/null | awk '{print $1}' || true)
if [ -n "$legacy" ]; then
	for u in $legacy; do
		say "retiring $u (the fork's old name): stop and disable"
		systemctl stop "$u" >>"$STATE/open5gs-migration.log" 2>&1 || true
		systemctl disable "$u" >>"$STATE/open5gs-migration.log" 2>&1 || true
	done
fi

# Enablement as before (links to the packages' unit files are replaced by
# links to ours), then one restart of each NF that was running.
for nf in $NFS; do
	u=open5gs-${nf}d.service
	[ "$(systemctl is-enabled "$u" 2>/dev/null || true)" != masked ] || systemctl unmask "$u" >/dev/null 2>&1
	if [ "$migrated" -eq 1 ]; then
		case "${was_enabled[$nf]}" in
		enabled) systemctl reenable "$u" >/dev/null 2>&1 ;;
		*) systemctl disable "$u" >/dev/null 2>&1 || true ;;
		esac
	fi
done
restart=()
for nf in $NFS; do
	[ "${was_active[$nf]}" = active ] && restart+=("open5gs-${nf}d.service")
done
if [ "${#restart[@]}" -gt 0 ] && { [ "$switched" -eq 1 ] || [ "$migrated" -eq 1 ] || [ "$units_changed" -eq 1 ]; }; then
	say "restarting ${#restart[@]} running NFs on the new build"
	systemctl restart "${restart[@]}"
	sleep 5
	failed=()
	for u in "${restart[@]}"; do
		systemctl --quiet is-active "$u" || failed+=("$u")
	done
	if [ "${#failed[@]}" -gt 0 ]; then
		if [ -n "$prev" ]; then
			die "not running after the restart: ${failed[*]} (journalctl -u <unit>; the previous build, $prev, is kept: README.md, Rollback)"
		fi
		die "not running after the restart: ${failed[*]} (journalctl -u <unit>)"
	fi
fi

# Keep the active build and the one before it.
cur=$(readlink "$ROOT")
for d in "$BUILDS"/*; do
	[ -d "$d" ] || continue
	[ "$d" = "$cur" ] || [ "$d" = "$prev" ] || rm -rf -- "$d"
done
rm -rf -- "$WORK"
say "active: $SOURCE_NAME $version @ $short ($ROOT -> $cur)"
