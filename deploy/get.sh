#!/usr/bin/env bash
# get.sh: Family Hub's one-command installer (docs/INSTALL.md, "Quick start: one command").
#
#   curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash
#   curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash -s -- --public-url https://hub.example.com --yes
#
# On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server (amd64 or arm64) it checks the machine, installs Docker Engine
# from Docker's own apt repository when it is missing, downloads the hub's latest release, asks a few questions (or
# takes the answers from flags), runs deploy/install.sh with them, brings the stack up, waits for the hub and prints
# the link for the first passkey. Running it again keeps the stack's data, keys and .env.
#
# The whole script is functions; main runs on the last line, so a download cut short runs nothing. It reads answers
# from /dev/tty, since its stdin is the download. It sends nothing anywhere but the downloads it names (Docker's apt
# repository, the hub's Git repository, the official-modules list) and Let's Encrypt, through Caddy.
set -euo pipefail

readonly DEFAULT_REPO=https://github.com/devXpro/family-hub.git
readonly DEFAULT_MODULES_URL=https://familyhub.devxpro.net/modules.txt
# Docker's apt signing key (https://docs.docker.com/engine/install/ubuntu/), the same for Ubuntu and Debian.
readonly DOCKER_KEY_FPR=9DC858229FC7DD38854AE2D88D81803C0EBFCD88
# install.sh refuses an older engine (docs/SECURITY.md, "The firewall").
readonly DOCKER_MIN=28.0.2
# The stack's memory limits add up to about 3.5 GiB (Mongo 2 GiB, the deployer 1 GiB, the hub and Caddy 256 MiB
# each) before any module; a "4 GB" server reports about 3.8 GiB.
readonly MIN_RAM_MB=3600
# The images (Go and Node build stages, Mongo) and their build cache, before any module.
readonly MIN_DISK_GB=10
readonly MAX_MODULES=50

usage() {
	cat <<'EOF'
usage: get.sh [options]            (as root; interactive when there is a terminal)

  --public-url <url>      the hub's address, https://<host> (e.g. https://hub.example.com)
  --mode <mode>           caddy (default: Caddy with automatic HTTPS from Let's Encrypt), tunnel (Cloudflare
                          Tunnel) or proxy (your own reverse proxy on this server)
  --email <addr>          Caddy mode: the e-mail of the ACME account (optional)
  --port <n>              proxy and Caddy mode: the hub's loopback port (default 8080)
  --modules-url <url>     the official-modules list (default https://familyhub.devxpro.net/modules.txt)
  --no-modules            do not offer the official modules
  --no-ufw                Caddy mode: never open ports 80 and 443 in an active UFW
  --dir <path>            the stack folder (default /opt/family-hub)
  --ref <tag|branch>      what to install (default: the latest release tag vX.Y.Z)
  --repo <url>            the hub's Git repository (default https://github.com/devXpro/family-hub.git)
  --src <path>            install this local checkout instead of downloading
  --token-file <path>     a GitHub token for private module repos (passed to install.sh)
  --tls <how>             Caddy mode, for tests: staging (Let's Encrypt's staging CA) or internal (Caddy's own CA)
  --yes                   answer every question with its default; nothing is asked
  --force                 install on an operating system that is not supported
  -h, --help              this text
EOF
}

# --- output ---

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
warn() { printf 'get.sh: warning: %s\n' "$*" >&2; }
die() {
	printf 'get.sh: %s\n' "$*" >&2
	exit 1
}

# --- pure helpers (deploy/get_test.go tests them by sourcing this file) ---

# trim prints $1 without leading and trailing white space.
trim() {
	local s=$1
	s=${s#"${s%%[![:space:]]*}"}
	s=${s%"${s##*[![:space:]]}"}
	printf '%s' "$s"
}

lower() { printf '%s' "$1" | LC_ALL=C tr '[:upper:]' '[:lower:]'; }

# valid_url accepts https://<host>[:<port>] with a domain name for the host: lower case, at least two labels, the
# last one starting with a letter. Passkeys bind to a domain, so an IP address or a single label is refused.
valid_url() {
	local u=$1 host port label
	local -a labels
	[[ $u =~ ^https://([a-z0-9.-]+)(:([0-9]{1,5}))?$ ]] || return 1
	host=${BASH_REMATCH[1]}
	port=${BASH_REMATCH[3]}
	if [ -n "$port" ]; then
		((10#$port >= 1 && 10#$port <= 65535)) || return 1
	fi
	((${#host} <= 253)) || return 1
	[[ $host == *.* && $host != *..* && $host != .* && $host != *. ]] || return 1
	IFS=. read -r -a labels <<<"$host"
	for label in "${labels[@]}"; do
		((${#label} <= 63)) || return 1
		[[ $label =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?$ ]] || return 1
	done
	[[ ${labels[${#labels[@]} - 1]} =~ ^[a-z] ]]
}

# normalize_url prints the answer to "the public URL" as the hub wants it: trimmed, lower case, https:// added when
# no scheme was typed, one trailing slash dropped. It fails on anything valid_url refuses.
normalize_url() {
	local u
	u=$(lower "$(trim "$1")")
	if [[ $u != *://* ]]; then
		u=https://$u
	fi
	u=${u%/}
	valid_url "$u" || return 1
	printf '%s\n' "$u"
}

# url_host and url_port split a valid URL; url_port prints nothing when there is none.
url_host() {
	local h=${1#https://}
	printf '%s\n' "${h%%:*}"
}
url_port() {
	local h=${1#https://}
	if [[ $h == *:* ]]; then
		printf '%s\n' "${h##*:}"
	fi
}

# url_fits_mode: Caddy's certificate and Cloudflare's edge serve port 443, so a port in the URL only works with an own
# reverse proxy.
url_fits_mode() {
	[ "$2" = proxy ] || [ -z "$(url_port "$1")" ]
}

# parse_mode maps an answer to the mode question (or --mode) to caddy, tunnel or proxy; empty is the default, caddy.
parse_mode() {
	case $(lower "$(trim "$1")") in
	'' | 1 | a | caddy) echo caddy ;;
	2 | b | tunnel | cloudflare) echo tunnel ;;
	3 | c | proxy) echo proxy ;;
	*) return 1 ;;
	esac
}

# mode_from_compose prints the mode of an existing stack from the include list of its compose.yml.
mode_from_compose() {
	if grep -Eq '^[[:space:]]*-[[:space:]]+src/deploy/compose\.caddy\.yml' "$1"; then
		echo caddy
	elif grep -Eq '^[[:space:]]*-[[:space:]]+src/deploy/compose\.proxy\.yml' "$1"; then
		echo proxy
	else
		echo tunnel
	fi
}

# answer_yes reads a yes/no answer: 0 yes, 1 no, 2 not an answer. Empty is the default, $2 (y or n).
answer_yes() {
	case $(lower "$(trim "$1")") in
	'') [ "$2" = y ] ;;
	y | yes) return 0 ;;
	n | no) return 1 ;;
	*) return 2 ;;
	esac
}

# valid_entry accepts one allowlist entry with explicit refs, host/owner/repo@ref[,ref…], and no wildcards. The
# deployer checks it again (internal/deployer/allow).
valid_entry() {
	[[ $1 =~ ^[a-z0-9.-]+\.[a-z]{2,}/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+@[A-Za-z0-9_./-]+(,[A-Za-z0-9_./-]+)*$ ]]
}

# parse_modules reads an official-modules list on stdin, one allowlist entry per line with an optional "# name"
# after it, and prints "<entry><TAB><name>" for each good line. Blank lines and lines starting with # are skipped,
# bad lines are reported on stderr and skipped, and at most MAX_MODULES entries are taken. A name is printable ASCII
# only (the list comes from the network and is shown in a terminal), at most 60 characters; without one, the repo's
# name stands in.
parse_modules() {
	local line entry name n=0 lineno=0
	while IFS= read -r line || [ -n "$line" ]; do
		lineno=$((lineno + 1))
		line=$(trim "${line%$'\r'}")
		case $line in '' | '#'*) continue ;; esac
		entry=$line
		name=""
		if [[ $line == *'#'* ]]; then
			entry=$(trim "${line%%#*}")
			name=$(trim "$(printf '%s' "${line#*#}" | LC_ALL=C tr -cd '[:print:]')")
		fi
		if ! valid_entry "$entry"; then
			printf 'get.sh: warning: the modules list, line %d: not host/owner/repo@ref,ref; skipped\n' "$lineno" >&2
			continue
		fi
		if [ -z "$name" ]; then
			name=${entry%%@*}
			name=${name##*/}
		fi
		n=$((n + 1))
		if ((n > MAX_MODULES)); then
			printf 'get.sh: warning: the modules list has more than %d entries; the rest are skipped\n' "$MAX_MODULES" >&2
			break
		fi
		printf '%s\t%s\n' "$entry" "${name:0:60}"
	done
}

# foreign_addrs prints the addresses of $1 (DNS answers) that are not among $2 (this server's), both
# space-separated.
foreign_addrs() {
	local a
	for a in $1; do
		case " $2 " in
		*" $a "*) ;;
		*) printf '%s\n' "$a" ;;
		esac
	done
}

# version_at_least A B: is version A (x.y.z…) at least B?
version_at_least() {
	local a1 a2 a3 b1 b2 b3
	IFS=. read -r a1 a2 a3 _ <<<"$1."
	IFS=. read -r b1 b2 b3 _ <<<"$2."
	a3=${a3%%[!0-9]*} b3=${b3%%[!0-9]*}
	((10#${a1:-0} != 10#${b1:-0})) && { ((10#${a1:-0} > 10#${b1:-0})); return; }
	((10#${a2:-0} != 10#${b2:-0})) && { ((10#${a2:-0} > 10#${b2:-0})); return; }
	((10#${a3:-0} >= 10#${b3:-0}))
}

# --- questions ---

INTERACTIVE=0

# ask <prompt> prints the prompt on the terminal and reads one line from it into ANSWER.
ask() {
	printf '%s' "$1" >/dev/tty
	IFS= read -r ANSWER </dev/tty || ANSWER=""
}

# confirm <question> <default y|n>: with --yes (or no terminal) the default, else asked until answered.
confirm() {
	local rc
	if [ "$INTERACTIVE" = 0 ]; then
		if [ "$2" = y ]; then say "$1 yes (the default)"; else say "$1 no (the default)"; fi
		[ "$2" = y ]
		return
	fi
	while :; do
		if [ "$2" = y ]; then ask "$1 [Y/n] "; else ask "$1 [y/N] "; fi
		rc=0
		answer_yes "$ANSWER" "$2" || rc=$?
		[ "$rc" = 2 ] || return "$rc"
	done
}

# --- settings (flags, then the wizard) ---

PUBLIC_URL=""
MODE=""
EMAIL=""
PORT=8080
MODULES_URL=$DEFAULT_MODULES_URL
MODULES=1
UFW=1
DIR=/opt/family-hub
REF=""
REPO=$DEFAULT_REPO
SRC=""
TOKEN_FILE=""
TLS=acme
YES=0
FORCE=0

EXISTING=0
EXISTING_MODE=""
MODULE_LIST="" # "<entry>\t<name>" lines the person agreed to
OPEN_UFW=0
HUB=""    # the checkout install.sh runs from
COMMIT="" # the commit verified for REF
WORK=""   # mktemp -d, removed on exit

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--public-url) PUBLIC_URL=${2:?--public-url needs a URL}; shift 2 ;;
		--mode) MODE=$(parse_mode "${2:?--mode needs caddy, tunnel or proxy}") || die "--mode must be caddy, tunnel or proxy"; shift 2 ;;
		--email) EMAIL=${2:?--email needs an address}; shift 2 ;;
		--port) PORT=${2:?--port needs a number}; shift 2 ;;
		--modules-url) MODULES_URL=${2:?--modules-url needs a URL}; shift 2 ;;
		--no-modules) MODULES=0; shift ;;
		--no-ufw) UFW=0; shift ;;
		--dir) DIR=${2:?--dir needs a path}; shift 2 ;;
		--ref) REF=${2:?--ref needs a tag or a branch}; shift 2 ;;
		--repo) REPO=${2:?--repo needs a URL}; shift 2 ;;
		--src) SRC=${2:?--src needs a path}; shift 2 ;;
		--token-file) TOKEN_FILE=${2:?--token-file needs a path}; shift 2 ;;
		--tls) TLS=${2:?--tls needs staging or internal}; shift 2 ;;
		--yes | -y) YES=1; shift ;;
		--force) FORCE=1; shift ;;
		-h | --help) usage; exit 0 ;;
		*) usage >&2; exit 2 ;;
		esac
	done
	if ! [[ $PORT =~ ^[0-9]{1,5}$ ]] || ((10#$PORT < 1 || 10#$PORT > 65535)); then
		die "--port must be a port number"
	fi
	[[ $TLS =~ ^(acme|staging|internal)$ ]] || die "--tls must be staging or internal"
	[[ $MODULES_URL == https://* ]] || die "--modules-url must be an https URL"
	[[ $DIR == /* ]] || die "--dir must be an absolute path"
	[[ $REPO == https://* || $REPO == file://* ]] || die "--repo must be an https URL"
	if [ -n "$SRC" ]; then
		[ -f "$SRC/deploy/install.sh" ] || die "--src $SRC is not a family-hub checkout"
		SRC=$(cd "$SRC" && pwd)
	fi
	if [ -n "$EMAIL" ]; then
		[[ $EMAIL =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || die "--email is not an e-mail address"
	fi
	if [ "$YES" = 0 ] && { : </dev/tty; } 2>/dev/null; then
		INTERACTIVE=1
	fi
}

# --- preflight ---

OS_ID=""
OS_CODENAME=""
ARCH=""

preflight_system() {
	local version pretty
	[ "$(id -u)" -eq 0 ] || die "run it as root: curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash"
	[ "$(uname -s)" = Linux ] || die "Family Hub runs on a Linux server"
	[ -r /etc/os-release ] || die "cannot tell the operating system: /etc/os-release is missing"
	# shellcheck disable=SC1091 # the system's own file
	OS_ID=$(. /etc/os-release && printf '%s' "${ID:-}")
	# shellcheck disable=SC1091
	version=$(. /etc/os-release && printf '%s' "${VERSION_ID:-}")
	# shellcheck disable=SC1091
	OS_CODENAME=$(. /etc/os-release && printf '%s' "${VERSION_CODENAME:-}")
	# shellcheck disable=SC1091
	pretty=$(. /etc/os-release && printf '%s' "${PRETTY_NAME:-$OS_ID $version}")
	case "$OS_ID:$version" in
	ubuntu:22.04 | ubuntu:24.04 | debian:12 | debian:13) ;;
	*)
		[ "$FORCE" = 1 ] ||
			die "$pretty is not supported: Ubuntu 22.04 or 24.04 and Debian 12 or 13 are. --force installs anyway," \
				"with Docker Engine $DOCKER_MIN or later and its Compose plugin installed beforehand."
		warn "$pretty is not supported; going on because of --force"
		OS_ID="" # never add Docker's apt repository for another system
		;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) die "the $(uname -m) architecture is not supported: amd64 and arm64 are" ;;
	esac
	if [ "$ARCH" = arm64 ] && ! grep -qw atomics /proc/cpuinfo 2>/dev/null; then
		warn "this CPU looks older than ARMv8.2-A (no 'atomics' in /proc/cpuinfo): MongoDB 8 needs ARMv8.2-A, so" \
			"the hub's database may not start (a Raspberry Pi 4 is too old; a Pi 5 is fine)"
	fi
}

preflight_resources() {
	local mem_kb mem_mb probe free_kb free_gb
	mem_kb=$(awk '/^MemTotal:/ {print $2}' /proc/meminfo)
	mem_mb=$((mem_kb / 1024))
	if ((mem_mb < MIN_RAM_MB)); then
		warn "this server has $mem_mb MiB of RAM; the stack needs about 4 GB (Mongo up to 2 GiB, the deployer 1 GiB," \
			"the hub 256 MiB) plus room for the modules and their builds"
	fi
	for probe in "$DIR" /var/lib/docker; do
		while [ ! -d "$probe" ]; do probe=$(dirname "$probe"); done
		free_kb=$(df -Pk "$probe" | awk 'NR == 2 {print $4}')
		free_gb=$((free_kb / 1024 / 1024))
		if ((free_gb < MIN_DISK_GB)); then
			warn "$probe has $free_gb GB free; the stack's images and builds need about $MIN_DISK_GB GB, before any module"
		fi
	done
}

# port_users <tcp|udp> <port> prints the listeners on that port, nothing when it is free.
port_users() {
	local flag=-Hltnp
	[ "$1" = udp ] && flag=-Hlunp
	ss "$flag" "( sport = :$2 )" 2>/dev/null || true
}

preflight_ports() {
	local busy
	[ "$EXISTING" = 0 ] || return 0 # the ports belong to the stack already
	command -v ss >/dev/null || { warn "ss is missing (iproute2): cannot check the ports"; return 0; }
	if [ "$MODE" = caddy ]; then
		for p in 80 443; do
			busy=$(port_users tcp "$p")
			[ -z "$busy" ] || die "port $p is taken, and Caddy needs ports 80 and 443:"$'\n'"$busy"$'\n'"Stop that service," \
				"or install with --mode proxy behind it."
		done
		busy=$(port_users udp 443)
		[ -z "$busy" ] || warn "UDP port 443 is taken: Caddy serves HTTP/3 there, and will do without it"
	fi
	if [ "$MODE" != tunnel ]; then
		busy=$(port_users tcp "$PORT")
		[ -z "$busy" ] || die "port $PORT is taken, and the hub listens on 127.0.0.1:$PORT in this mode:"$'\n'"$busy"$'\n'"Pass --port <a free port>."
	fi
}

# local_addrs prints this server's global addresses, space-separated.
local_addrs() {
	local out=""
	if command -v ip >/dev/null; then
		out=$(ip -o addr show scope global 2>/dev/null | awk '{sub(/\/.*/, "", $4); print $4}' | tr '\n' ' ')
	fi
	if [ -z "$out" ] && command -v hostname >/dev/null; then
		out=$(hostname -I 2>/dev/null || true)
	fi
	trim "$out"
}

# resolve prints the host's IPv4 and IPv6 addresses, space-separated (the system's resolver, /etc/hosts included).
resolve() {
	{
		getent ahostsv4 "$1" 2>/dev/null | awk '{print $1}'
		getent ahostsv6 "$1" 2>/dev/null | awk '{print $1}' | grep -v '^::ffff:'
	} | sort -u | tr '\n' ' ' || true
}

check_dns() {
	local host addrs mine foreign
	host=$(url_host "$PUBLIC_URL")
	addrs=$(trim "$(resolve "$host")")
	case "$MODE" in
	tunnel)
		if [ -n "$addrs" ]; then
			say "$host has a DNS record ($addrs). The tunnel adds its own CNAME; if a record is there already," \
				"\`hub admin cloudflare connect\` stops and tells you to run it with --overwrite-dns."
		fi
		return 0
		;;
	proxy)
		[ -n "$addrs" ] || warn "$host does not resolve yet: point its DNS record at the server your reverse proxy runs on"
		return 0
		;;
	esac
	mine=$(local_addrs)
	if [ -z "$addrs" ]; then
		say "$host does not resolve yet. Caddy gets its certificate only once it does: create an A record for $host"
		say "(and an AAAA record for IPv6) at your DNS provider with this server's public address."
		say "This server's addresses: ${mine:-unknown}"
	else
		foreign=$(trim "$(foreign_addrs "$addrs" "$mine" | tr '\n' ' ')")
		if [ -z "$foreign" ]; then
			say "$host points at this server ($addrs)."
			return 0
		fi
		say "$host points at $addrs, but $foreign is not an address of this server (${mine:-unknown})."
		say "Behind NAT (a cloud's public IP, a home router) that may be right, if ports 80 and 443 of that address"
		say "reach this server. Otherwise fix the A/AAAA records of $host: Let's Encrypt connects to every one of them."
	fi
	if [ "$INTERACTIVE" = 1 ]; then
		confirm "Go on anyway? Caddy keeps retrying until the DNS is right." n || die "stopped: fix the DNS of $host, then run this again"
	else
		warn "going on: Caddy keeps retrying the certificate until the DNS of $host is right"
	fi
}

# --- the wizard ---

load_existing() {
	if [ -f "$DIR/.env" ]; then
		EXISTING=1
		local url
		url=$(sed -n 's/^FH_PUBLIC_URL=//p' "$DIR/.env" | tail -n 1)
		if [ -n "$PUBLIC_URL" ] && [ "$(normalize_url "$PUBLIC_URL" || true)" != "$url" ]; then
			die "$DIR already holds a hub for $url, and passkeys are bound to that address; this installer does not" \
				"move it. Run it without --public-url to update the stack's setup, or pick another --dir."
		fi
		PUBLIC_URL=$url
		if [ -f "$DIR/compose.yml" ]; then
			EXISTING_MODE=$(mode_from_compose "$DIR/compose.yml")
			if [ -n "$MODE" ] && [ "$MODE" != "$EXISTING_MODE" ]; then
				warn "the stack in $DIR runs in $EXISTING_MODE mode and keeps it (docs/INSTALL.md says how to switch)"
			fi
			MODE=$EXISTING_MODE
		fi
		say "Found the stack in $DIR ($PUBLIC_URL${MODE:+, $MODE mode}): its data, keys and .env are kept."
	fi
}

wizard() {
	local u
	if [ -z "$PUBLIC_URL" ]; then
		[ "$INTERACTIVE" = 1 ] || die "--public-url is required with --yes or without a terminal"
		say ""
		say "The hub's public address: passkeys and the assistants' connectors are bound to it, so pick it once."
		while :; do
			ask "Public URL (e.g. https://hub.example.com): "
			if u=$(normalize_url "$ANSWER"); then
				PUBLIC_URL=$u
				break
			fi
			say "That is not https://<domain name>. A domain you control, e.g. https://hub.example.com."
		done
	fi
	if [ "$EXISTING" = 0 ]; then
		PUBLIC_URL=$(normalize_url "$PUBLIC_URL") || die "--public-url must be https://<domain name>, e.g. https://hub.example.com"
	fi

	if [ -z "$MODE" ]; then
		if [ "$INTERACTIVE" = 1 ]; then
			say ""
			say "How does the hub reach the internet?"
			say "  1) Caddy: automatic HTTPS from Let's Encrypt on this server's ports 80 and 443 (any VPS)"
			say "  2) Cloudflare Tunnel: no open ports; the domain's zone must be on Cloudflare"
			say "  3) My own reverse proxy on this server (nginx, HAProxy, Caddy) forwards to the hub"
			while :; do
				ask "Mode [1]: "
				MODE=$(parse_mode "$ANSWER") && break
			done
		else
			MODE=caddy
		fi
	fi
	url_fits_mode "$PUBLIC_URL" "$MODE" || die "$PUBLIC_URL has a port; in $MODE mode the hub is served on port 443"
	if [ "$MODE" != caddy ] && { [ -n "$EMAIL" ] || [ "$TLS" != acme ]; }; then
		die "--email and --tls belong to Caddy mode"
	fi
	if [ "$MODE" = caddy ] && [ "$EXISTING" = 0 ] && [ -z "$EMAIL" ] && [ "$TLS" = acme ] && [ "$INTERACTIVE" = 1 ]; then
		say ""
		say "An e-mail for the Let's Encrypt account is optional (Caddy renews the certificate by itself)."
		while :; do
			ask "E-mail (Enter to skip): "
			EMAIL=$(trim "$ANSWER")
			[ -z "$EMAIL" ] && break
			[[ $EMAIL =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] && break
			say "That is not an e-mail address."
		done
	fi
}

ufw_active() {
	local s
	command -v ufw >/dev/null || return 1
	s=$(ufw status 2>/dev/null) || return 1
	grep -q '^Status: active' <<<"$s"
}

ask_firewall() {
	local rules
	[ "$MODE" = caddy ] || return 0
	if ufw_active; then
		rules=$(ufw status 2>/dev/null || true)
		if grep -Eq '^80/tcp +ALLOW +Anywhere' <<<"$rules" && grep -Eq '^443/tcp +ALLOW +Anywhere' <<<"$rules"; then
			say "UFW allows 80/tcp and 443/tcp already."
		elif [ "$UFW" = 0 ]; then
			warn "UFW is active and --no-ufw was given: allow 80/tcp, 443/tcp and 443/udp yourself, or Caddy is unreachable"
		elif confirm "UFW is active. Allow 80/tcp, 443/tcp and 443/udp (HTTP/3) for Caddy?" y; then
			OPEN_UFW=1
		else
			warn "UFW stays as it is: Caddy cannot get a certificate or serve the hub until 80 and 443 are allowed"
		fi
	elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
		warn "firewalld is running: allow 80/tcp, 443/tcp and 443/udp yourself (firewall-cmd --add-service=http" \
			"--add-service=https --permanent && firewall-cmd --reload)"
	fi
}

ask_modules() {
	local list
	[ "$MODULES" = 1 ] || return 0
	if ! command -v curl >/dev/null; then
		warn "curl is missing: the official modules are skipped"
		return 0
	fi
	step "The official modules list ($MODULES_URL)"
	if ! list=$(curl -fsSL --proto '=https' --tlsv1.2 --max-time 20 --max-filesize 65536 "$MODULES_URL" 2>&1); then
		warn "cannot read the official modules list (${list:0:200}); going on without it"
		return 0
	fi
	list=$(printf '%s\n' "$list" | parse_modules)
	if [ -z "$list" ]; then
		warn "the official modules list has no entries; going on without it"
		return 0
	fi
	say "The allowlist decides which repositories this hub may build and run, with the hub's trust: adding the"
	say "official list means trusting its publisher with those repositories (docs/INSTALL.md, \"Which repos\")."
	printf '%s\n' "$list" | while IFS=$'\t' read -r entry name; do
		printf '  %-24s %s\n' "$name" "$entry"
	done
	if confirm "Add the official modules to the allowlist?" y; then
		MODULE_LIST=$list
	fi
}

# --- packages and Docker ---

apt_install() {
	DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends "$@" </dev/null
}

ensure_packages() {
	local missing=() cmd pkg
	for pair in git:git curl:curl gpg:gnupg ss:iproute2 setpriv:util-linux getent:libc-bin; do
		cmd=${pair%%:*} pkg=${pair#*:}
		command -v "$cmd" >/dev/null || missing+=("$pkg")
	done
	[ -e /etc/ssl/certs/ca-certificates.crt ] || missing+=(ca-certificates)
	((${#missing[@]} > 0)) || return 0
	[ -n "$OS_ID" ] || die "missing: ${missing[*]}; install them and run this again"
	step "Installing ${missing[*]}"
	DEBIAN_FRONTEND=noninteractive apt-get update -q </dev/null
	apt_install "${missing[@]}"
}

install_docker() {
	local key keys primary
	[ -n "$OS_ID" ] || die "Docker is missing: install Docker Engine $DOCKER_MIN or later with its Compose plugin" \
		"(https://docs.docker.com/engine/install/), then run this again"
	step "Installing Docker Engine from Docker's apt repository (download.docker.com)"
	key="$WORK/docker.asc"
	curl -fsSL --proto '=https' --tlsv1.2 "https://download.docker.com/linux/$OS_ID/gpg" -o "$key"
	# The file must hold exactly one key, Docker's release key (its subkeys aside).
	keys=$(gpg --batch --show-keys --with-colons "$key" 2>/dev/null) || die "cannot read Docker's apt key"
	primary=$(printf '%s\n' "$keys" | awk -F: '$1 == "pub" {getline; print $10}')
	[ "$primary" = "$DOCKER_KEY_FPR" ] ||
		die "Docker's apt key is not the one expected ($DOCKER_KEY_FPR) but '$primary'. Nothing was installed."
	install -m 0755 -d /etc/apt/keyrings
	install -m 0644 "$key" /etc/apt/keyrings/docker.asc
	printf 'deb [arch=%s signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/%s %s stable\n' \
		"$(dpkg --print-architecture)" "$OS_ID" "$OS_CODENAME" >/etc/apt/sources.list.d/docker.list
	DEBIAN_FRONTEND=noninteractive apt-get update -q </dev/null
	apt_install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
	systemctl enable --now docker >/dev/null 2>&1 || true
}

ensure_docker() {
	local v backend
	if ! command -v docker >/dev/null; then
		install_docker
	fi
	v=$(docker version --format '{{.Server.Version}}' 2>/dev/null) ||
		die "cannot reach the Docker daemon (systemctl status docker)"
	version_at_least "$v" "$DOCKER_MIN" ||
		die "Docker $v is too old: Family Hub needs $DOCKER_MIN or later. Remove the distribution's docker.io" \
			"package (apt-get remove docker.io) and run this again to install Docker's own packages."
	docker compose version >/dev/null 2>&1 ||
		die "the Docker Compose plugin is missing: apt-get install docker-compose-plugin (Docker's repository)"
	# The hub's firewall hooks into Docker's iptables chains; Docker's opt-in nftables backend has none.
	backend=$(docker info --format '{{.FirewallBackend.Driver}}' 2>/dev/null || true)
	case "$backend" in
	nftables*) die "Docker runs its nftables firewall backend; the hub's firewall needs the iptables one (docs/SECURITY.md)" ;;
	esac
	say "Docker $v"
}

# --- the hub's code ---

# remote_commit prints the commit REF names in REPO (a tag, peeled, or a branch), nothing when it names neither.
remote_commit() {
	local refs
	refs=$(git ls-remote "$REPO" "refs/tags/$REF" "refs/tags/$REF^{}" "refs/heads/$REF") || return 1
	printf '%s\n' "$refs" | awk -v t="refs/tags/$REF^{}" '$2 == t {print $1; exit}' | grep . ||
		printf '%s\n' "$refs" | awk -v t="refs/tags/$REF" '$2 == t {print $1; exit}' | grep . ||
		printf '%s\n' "$refs" | awk -v t="refs/heads/$REF" '$2 == t {print $1; exit}'
}

fetch_hub() {
	if [ -n "$SRC" ]; then
		HUB=$SRC
		say "Installing from the local checkout $SRC"
		return 0
	fi
	if [ -z "$REF" ]; then
		REF=$(git ls-remote --tags --refs "$REPO" 'refs/tags/v*' |
			sed -n 's|^[0-9a-f]*[[:space:]][[:space:]]*refs/tags/\(v[0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)$|\1|p' |
			sort -t . -k 1.2,1n -k 2,2n -k 3,3n | tail -n 1) || die "cannot list the release tags of $REPO"
		[ -n "$REF" ] || die "$REPO has no release tag vX.Y.Z: pass --ref <tag or branch>"
	fi
	step "Downloading Family Hub $REF"
	COMMIT=$(remote_commit) || die "cannot reach $REPO"
	[ -n "$COMMIT" ] || die "$REPO has no tag or branch $REF"
	HUB="$WORK/family-hub"
	git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$REF" "$REPO" "$HUB" </dev/null
	[ "$(git -C "$HUB" rev-parse HEAD)" = "$COMMIT" ] ||
		die "the download of $REF is not the commit $REPO names for it ($COMMIT); nothing was installed"
	say "$REF is commit $COMMIT"
	if [ "$MODE" = caddy ] && ! grep -q -- '--caddy)' "$HUB/deploy/install.sh"; then
		die "$REF predates Caddy mode: install a newer release, or pick another --mode"
	fi
}

# --- install ---

dc() { docker compose --project-directory "$DIR" -f "$DIR/compose.yml" "$@"; }

run_install() {
	local had_src=0 args=(--dir "$DIR" --public-url "$PUBLIC_URL" --no-up)
	[ -e "$DIR/src" ] && had_src=1
	# This script prints the next steps itself (and does most of them); an older install.sh has no --no-next.
	if grep -q -- '--no-next)' "$HUB/deploy/install.sh"; then
		args+=(--no-next)
	fi
	case "$MODE" in
	caddy)
		args+=(--caddy --port "$PORT" --caddy-tls "$TLS")
		[ -z "$EMAIL" ] || args+=(--acme-email "$EMAIL")
		;;
	proxy) args+=(--proxy --port "$PORT") ;;
	esac
	if [ -n "$SRC" ]; then
		args+=(--src "$SRC")
	else
		args+=(--repo "$REPO" --ref "$REF")
	fi
	[ -z "$TOKEN_FILE" ] || args+=(--token-file "$TOKEN_FILE")
	step "Preparing the stack in $DIR (deploy/install.sh)"
	bash "$HUB/deploy/install.sh" "${args[@]}" </dev/null
	if [ "$had_src" = 1 ]; then
		say "src/ is kept at $(git -C "$DIR/src" describe --tags --always 2>/dev/null || echo 'its version'); to" \
			"upgrade, see docs/INSTALL.md, \"Upgrades\""
	elif [ -n "$COMMIT" ] && [ "$(git -C "$DIR/src" rev-parse HEAD)" != "$COMMIT" ]; then
		die "src/ is not at $COMMIT, the commit verified for $REF: remove $DIR/src and run this again"
	fi
}

open_firewall() {
	[ "$OPEN_UFW" = 1 ] || return 0
	step "Allowing 80/tcp, 443/tcp and 443/udp in UFW"
	ufw allow 80/tcp comment 'Family Hub: Caddy' >/dev/null
	ufw allow 443/tcp comment 'Family Hub: Caddy' >/dev/null
	ufw allow 443/udp comment 'Family Hub: Caddy (HTTP/3)' >/dev/null
	say "done (ufw status lists them)"
}

start_stack() {
	step "Building and starting the stack (the first build takes several minutes)"
	dc up -d --build --remove-orphans
}

# hub_status prints `hub admin status`, nothing when the hub does not answer. Callers grep a variable, never a pipe:
# grep -q would close the pipe early, and with pipefail the writer's SIGPIPE would fail the test.
hub_status() {
	dc exec -T hub hub admin status 2>/dev/null </dev/null || true
}

# hub_http: in proxy and Caddy mode, does the hub answer /healthz on its loopback port? (Always yes in tunnel mode,
# which publishes no port.)
hub_http() {
	local port
	[ "$MODE" != tunnel ] || return 0
	port=$(sed -n 's/^FH_PORT=//p' "$DIR/.env" | tail -n 1)
	[ "$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 "http://127.0.0.1:${port:-8080}/healthz" || true)" = 200 ]
}

# wait_hub waits until the hub answers on its admin socket with its database up, and on its port.
wait_hub() {
	local i out
	step "Waiting for the hub"
	for i in $(seq 1 100); do
		if out=$(dc exec -T hub hub admin status 2>/dev/null) && grep -q '^database  *ok' <<<"$out" && hub_http; then
			say "the hub is up"
			return 0
		fi
		[ "$i" != 1 ] || say "(Mongo initializes its replica set on the first start: up to a minute or two)"
		sleep 3
	done
	die "the hub did not come up within 5 minutes: docker compose -f $DIR/compose.yml logs hub mongo"
}

# check_https asks Caddy for the hub's /healthz over HTTPS on this server, with the certificate Caddy got.
check_https() {
	local host i code tls_args=()
	local rules
	[ "$MODE" = caddy ] || return 0
	host=$(url_host "$PUBLIC_URL")
	case "$(sed -n 's/^FH_CADDY_TLS=//p' "$DIR/.env" | tail -n 1)" in
	internal) tls_args=(--cacert "$DIR/data/caddy/data/caddy/pki/authorities/local/root.crt") ;;
	staging) tls_args=(--insecure) ;; # the staging CA is untrusted by design: only the answer is checked
	esac
	step "Waiting for Caddy's certificate of $host"
	for i in $(seq 1 40); do
		code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 --resolve "$host:443:127.0.0.1" \
			"${tls_args[@]}" "https://$host/healthz" 2>/dev/null || true)
		if [ "$code" = 200 ]; then
			say "https://$host answers with a valid certificate"
			return 0
		fi
		sleep 3
	done
	warn "https://$host has no working certificate yet. Caddy keeps trying; check that the DNS of $host points here" \
		"and that ports 80 and 443 are reachable from the internet: docker compose -f $DIR/compose.yml logs caddy"
}

connect_tunnel() {
	local host
	[ "$MODE" = tunnel ] || return 0
	host=$(url_host "$PUBLIC_URL")
	if grep -q "^tunnel  *$host via" <<<"$(hub_status)"; then
		say "The Cloudflare Tunnel of $host is connected."
	else
		step "Cloudflare Tunnel: open the link below in a browser signed in to Cloudflare and authorize the zone"
		if dc exec -T hub hub admin cloudflare connect --hostname "$host" </dev/null; then
			dc restart cloudflared
		else
			warn "the tunnel is not connected. Run it again from $DIR:"$'\n'"  docker compose exec hub hub admin" \
				"cloudflare connect --hostname $host"$'\n'"  docker compose restart cloudflared"
		fi
	fi
	cat <<EOF

Required: a Cloudflare Cache Rule, so the edge never caches the hub's answers (docs/INSTALL.md, "Cloudflare rules").
In the dashboard: the zone of $host, Caching, Cache Rules, Create rule; name it "family-hub: never cache", choose
"Custom filter expression", Edit expression, paste this, and set Cache eligibility to "Bypass cache":

(http.host eq "$host" and (
  starts_with(http.request.uri.path, "/api/") or
  starts_with(http.request.uri.path, "/oauth/") or
  starts_with(http.request.uri.path, "/mcp/") or
  starts_with(http.request.uri.path, "/.well-known/")))
EOF
}

add_modules() {
	local entry name out
	[ -n "$MODULE_LIST" ] || return 0
	step "Adding the official modules to the allowlist"
	while IFS=$'\t' read -r entry name; do
		if out=$(dc exec -T deployer deployer allow add "$entry" 2>&1 </dev/null); then
			say "  $name: ${out:-added}"
		else
			warn "$name ($entry) was not added: $out"
		fi
	done <<<"$MODULE_LIST"
}

setup_link() {
	local rc=0
	local status
	status=$(hub_status)
	if grep -q '^superadmin  *set' <<<"$status"; then
		say ""
		say "The hub has its superadmin already: sign in at $PUBLIC_URL with your passkey."
		return 0
	fi
	if ! grep -q '^superadmin  *none yet' <<<"$status"; then
		warn "cannot read the hub's status; for the setup link run, from $DIR: docker compose exec hub hub admin setup-link"
		return 0
	fi
	step "The link for your first passkey"
	dc exec -T hub hub admin --qr setup-link </dev/null || rc=$?
	if [ "$rc" = 2 ]; then # a hub without --qr
		rc=0
		dc exec -T hub hub admin setup-link </dev/null || rc=$?
	fi
	[ "$rc" = 0 ] || warn "no setup link: run docker compose exec hub hub admin setup-link from $DIR"
}

next_steps() {
	cat <<EOF

Family Hub is installed in $DIR ($PUBLIC_URL, $MODE mode).

Next:
  1. Open the setup link above on your phone (or scan the QR code) and make the first passkey. The link works once,
     for 15 minutes; a new one: cd $DIR && docker compose exec hub hub admin setup-link
  2. Sign in, open Admin, Install a module: pick an allowed repository and install it. Then Family, Services:
     switch it on and connect it from ChatGPT or Claude with the address shown there.
  3. Everything at a glance: cd $DIR && docker compose exec hub hub admin status

The guide: https://github.com/devXpro/family-hub/blob/main/docs/INSTALL.md
EOF
}

cleanup() {
	if [ -n "$WORK" ] && [ -d "$WORK" ]; then
		rm -rf -- "$WORK"
	fi
}

main() {
	parse_args "$@"
	preflight_system
	umask 022
	WORK=$(mktemp -d)
	trap cleanup EXIT
	ensure_packages
	load_existing
	wizard
	ask_firewall
	ask_modules
	preflight_resources
	preflight_ports
	check_dns
	ensure_docker
	fetch_hub
	run_install
	open_firewall
	start_stack
	wait_hub
	check_https
	connect_tunnel
	add_modules
	setup_link
	next_steps
}

# Sourced by the tests: functions only. Run (a file or a pipe into bash): main.
if [[ ${BASH_SOURCE[0]:-$0} == "$0" ]]; then
	main "$@"
fi
