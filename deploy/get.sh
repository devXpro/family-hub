#!/usr/bin/env bash
# get.sh: Family Hub's one-command installer (docs/INSTALL.md, "Quick start: one command").
#
#   curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash
#   curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash -s -- --public-url https://hub.example.com --yes
#
# On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server (amd64 or arm64) it checks the machine, installs Docker Engine
# from Docker's own apt repository when it is missing, downloads the hub's latest release, asks a few questions (or
# takes the answers from flags), runs deploy/install.sh with them, brings the stack up, waits for the hub, makes it
# reachable (Caddy's certificate, the Cloudflare Tunnel, or a check of the person's own reverse proxy), installs the
# official modules the person accepted and prints the link for the first passkey. Running it again keeps the stack's
# data, keys and .env, and does only what is missing: it offers only the official modules it never asked about, and
# installs again only those it was asked to install and could not (data/official-modules).
#
# It ends with 0 only when all of that worked. When the hub cannot be reached from outside it says why, prints no
# setup link and exits 1; when a module failed it names it and exits 1, the hub up. Either way the same command, run
# again, finishes the job.
#
# The whole script is functions; main runs on the last line, so a download cut short runs nothing. It reads answers
# from /dev/tty, since its stdin is the download. It sends nothing anywhere but the downloads it names (Docker's apt
# repository, the hub's Git repository, the official-modules list and the modules' repositories, whose manifests it
# reads before asking) and Let's Encrypt, through Caddy; in tunnel mode it asks for the public URL through Cloudflare,
# resolving it with Cloudflare's DNS over HTTPS when this server's resolver does not know the name yet.
set -euo pipefail

readonly DEFAULT_REPO=https://github.com/devXpro/family-hub.git
readonly DEFAULT_MODULES_URL=https://familyhub.devxpro.net/modules.txt
readonly ONE_LINER="curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash"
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
  --no-modules            do not offer the official modules (with --yes they are installed: allowed, built, started)
  --no-ufw                Caddy mode: never open ports 80 and 443 in an active UFW
  --dir <path>            the stack folder (default /opt/family-hub)
  --ref <tag|branch>      what to install (default: the latest release tag vX.Y.Z)
  --repo <url>            the hub's Git repository (default https://github.com/devXpro/family-hub.git)
  --src <path>            install this local checkout instead of downloading
  --token-file <path>     a GitHub token for private module repos (passed to install.sh)
  --tls <how>             Caddy mode, for tests: staging (Let's Encrypt's staging CA) or internal (Caddy's own CA)
  --overwrite-dns         tunnel mode: replace a DNS record the hub's host has already with the tunnel's CNAME
  --proxy-ca <file>       proxy mode: the CA certificate (PEM) of your proxy's certificate when browsers do not
                          trust it by themselves (Cloudflare's Origin CA behind Cloudflare's proxy, an internal CA)
  --yes                   answer every question with its default (the official modules too); nothing is asked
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

# valid_entry accepts one allowlist entry with explicit refs, host/owner/repo@ref[,ref…], by the deployer's own rules
# (internal/deployer/allow, which checks it again): no wildcards; a host name of lower-case labels; an owner and a repo
# that start with a letter or a digit; refs that git reads as plain branch or tag names or commits, starting with a
# letter, a digit or "_" (never "-", which git would take for an option), without "..", "//", or a trailing "/", "."
# or ".lock".
valid_entry() {
	local repo=${1%%@*} refs=${1#*@} ref
	local -a list
	[[ $1 == *@* ]] || return 1
	[[ $repo =~ ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+/[A-Za-z0-9][A-Za-z0-9._-]{0,99}/[A-Za-z0-9][A-Za-z0-9._-]{0,99}$ ]] ||
		return 1
	[[ $refs =~ ^[^,]+(,[^,]+)*$ ]] || return 1
	IFS=, read -r -a list <<<"$refs"
	for ref in "${list[@]}"; do
		[[ $ref =~ ^[A-Za-z0-9_][A-Za-z0-9._/-]{0,199}$ ]] || return 1
		case $ref in *..* | *//* | */ | *. | *.lock) return 1 ;; esac
	done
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

# manifest_caps reads a module's hub-module.yaml on stdin and prints, in one line, what it declares it may do: the
# hosts it reaches (egress, which the hub does not enforce), the notifications it sends (notify) and the secrets it
# needs. Only these top-level keys are read, as block lists ("- item") or flow lists ("[a, b]").
manifest_caps() {
	LC_ALL=C tr -d '\r' | awk '
	function add(k, v) {
		gsub(/^[ \t]+|[ \t]+$/, "", v)
		gsub(/^["\047]|["\047]$/, "", v)
		gsub(/[^[:print:]]/, "", v)
		if (v == "") return
		seen[k] = seen[k] (seen[k] == "" ? "" : ", ") v
	}
	/^[A-Za-z_][A-Za-z0-9_]*:/ {
		cur = ""
		k = $0; sub(/:.*/, "", k)
		v = $0; sub(/^[^:]*:[ \t]*/, "", v); sub(/[ \t]+#.*$/, "", v)
		if (k != "egress" && k != "notify" && k != "secrets") next
		if (v ~ /^\[/) {
			gsub(/[][]/, "", v)
			n = split(v, a, ",")
			for (i = 1; i <= n; i++) add(k, a[i])
		} else if (v != "") {
			add(k, v)
		} else {
			cur = k
		}
		next
	}
	/^[ \t]+-[ \t]/ && cur != "" { v = $0; sub(/^[ \t]+-[ \t]+/, "", v); sub(/[ \t]+#.*$/, "", v); add(cur, v); next }
	/^[^ \t#]/ { cur = "" }
	END {
		out = "egress: " (seen["egress"] == "" ? "none declared" : seen["egress"])
		out = out "; " (seen["notify"] == "" ? "no notifications" : "notifications: " seen["notify"])
		out = out "; " (seen["secrets"] == "" ? "no secrets" : "secrets: " seen["secrets"])
		print substr(out, 1, 300)
	}'
}

# clean drops the control characters of its input but newline and tab: text from the network (a module's build log,
# a manifest's name) reaches root's terminal.
clean() { LC_ALL=C tr -d '\000-\010\013-\037\177'; }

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

# cpu_check <amd64|arm64> <cpuinfo file>: MongoDB 8, the hub's database, needs AVX on amd64 and ARMv8.2-A (its
# atomics) on arm64. It prints what is missing and returns 1 when Mongo cannot run (no AVX), 2 when it may not (an
# older ARM core), 0 when the CPU is fine.
cpu_check() {
	case $1 in
	amd64)
		grep -qw avx "$2" 2>/dev/null && return 0
		say "this CPU has no AVX (no 'avx' in /proc/cpuinfo), and MongoDB 8, the hub's database, needs it on" \
			"amd64: it would not start. Pick a server whose CPU has AVX (every current cloud server does; older" \
			"Celeron, Pentium and Atom chips do not); on a virtual machine of your own, give it the host's CPU model" \
			"(Proxmox, QEMU, libvirt: CPU type host). Nothing was installed."
		return 1
		;;
	arm64)
		grep -qw atomics "$2" 2>/dev/null && return 0
		say "this CPU looks older than ARMv8.2-A (no 'atomics' in /proc/cpuinfo): MongoDB 8 needs" \
			"ARMv8.2-A, so the hub's database may not start (a Raspberry Pi 4 is too old; a Pi 5 is fine)"
		return 2
		;;
	esac
	return 0
}

# module_source prints the source `hub admin module install` takes for an allowlist entry: the repo at the entry's
# first ref (github.com/example/notes@main,stable → github.com/example/notes@main).
module_source() {
	local refs=${1#*@}
	printf '%s@%s\n' "${1%%@*}" "${refs%%,*}"
}

# rerun_command prints the one command that finishes an install: the one-liner with the arguments this run got
# (ORIG_ARGS), and $1 more when given.
rerun_command() {
	local cmd=$ONE_LINER a
	local -a args=()
	if ((${#ORIG_ARGS[@]} > 0)); then
		args=("${ORIG_ARGS[@]}")
	fi
	if [ -n "${1:-}" ]; then
		args+=("$1")
	fi
	if ((${#args[@]} > 0)); then
		cmd+=" -s --"
		for a in "${args[@]}"; do
			cmd+=" $(printf '%q' "$a")"
		done
	fi
	printf '%s\n' "$cmd"
}

# own_tunnel <host> <tunnel.json>: does the stack's tunnel record name host, i.e. is the CNAME of host the stack's
# own?
own_tunnel() {
	[ -f "$2" ] && grep -Fq "\"hostname\": \"$1\"" "$2"
}

# proxy_diagnosis <curl exit code> <HTTP code> <curl's message> <host> <public port> <hub port> says what is wrong
# when the reverse proxy on this server does not answer https://<host>[:<public port>]/healthz with the hub's 200; it
# prints nothing when it does. Each message ends without a full stop.
proxy_diagnosis() {
	local rc=$1 code=$2 msg=$3 host=$4 pport=$5 port=$6
	case $rc in
	0)
		case $code in
		200) return 0 ;;
		502 | 503 | 504)
			say "port $pport answers for $host, but cannot reach the hub (HTTP $code): forward to" \
				"http://127.0.0.1:$port (nginx: proxy_pass http://127.0.0.1:$port;)"
			;;
		*)
			say "port $pport answers for $host, but not with the hub (HTTP $code): the server block of $host is" \
				"missing (server_name $host), or it forwards elsewhere than http://127.0.0.1:$port"
			;;
		esac
		;;
	7)
		say "nothing listens on port $pport of this server: start your reverse proxy with a server block for $host" \
			"(listen $pport ssl)"
		;;
	28) say "port $pport of this server does not answer in time (is your reverse proxy up, a firewall in the way?)" ;;
	35 | 51 | 53 | 54 | 58 | 59 | 60 | 66 | 77 | 80 | 82 | 83 | 90 | 91)
		say "the certificate your proxy serves for $host is not one a browser trusts for it ($msg): use a" \
			"certificate issued for $host, e.g. by Let's Encrypt (certbot), and point ssl_certificate at it; for a" \
			"certificate of another CA on purpose (Cloudflare's Origin CA behind Cloudflare's proxy, an internal CA)," \
			"run this again with --proxy-ca <that CA's certificate>"
		;;
	52 | 56) say "port $pport of this server does not speak HTTPS for $host ($msg)" ;;
	*) say "https://$host/healthz cannot be read here ($msg)" ;;
	esac
}

# --- the official modules' state (data/official-modules) ---

# The official modules this installer has asked about, one line per repo: "<entry><TAB><name><TAB><state>", the
# state installed, pending (accepted, not installed yet) or declined. A run offers only the list's modules that are
# not in it, installs the pending ones again without asking, and never touches the others: a module someone removed
# in Admin is not added back.
modules_state() { printf '%s\n' "$DIR/data/official-modules"; }

# repo_key prints the repo of an allowlist entry in lower case: the state's key.
repo_key() { lower "${1%%@*}"; }

# state_of <entry> prints the state recorded for the entry's repo, nothing when there is none.
state_of() {
	local f
	f=$(modules_state)
	[ -f "$f" ] || return 0
	awk -F'\t' -v k="$(repo_key "$1")" 'tolower(substr($1, 1, index($1, "@") - 1)) == k {s = $3} END {if (s != "") print s}' "$f"
}

# set_state <entry> <name> <state> records the state of the entry's repo, in its line's place (root's file, 0600).
set_state() {
	local f
	f=$(modules_state)
	[ -d "${f%/*}" ] || return 0
	{ [ ! -f "$f" ] || cat "$f"; } | LINE="$1"$'\t'"$2"$'\t'"$3" awk -F'\t' -v k="$(repo_key "$1")" '
		tolower(substr($1, 1, index($1, "@") - 1)) == k { if (!done) print ENVIRON["LINE"]; done = 1; next }
		{ print }
		END { if (!done) print ENVIRON["LINE"] }' >"$f.new"
	chmod 600 "$f.new"
	mv -f "$f.new" "$f"
}

# module_manifest <entry> prints the hub-module.yaml of the entry's repo at its first ref: a shallow clone that
# fetches no file but that one. Nothing when it cannot be read (a private repo, a ref that is a commit, no network).
module_manifest() {
	local repo=${1%%@*} refs=${1#*@} d
	d=$(mktemp -d "$WORK/manifest.XXXXXX")
	GIT_TERMINAL_PROMPT=0 timeout 30 git -c advice.detachedHead=false clone --quiet --depth 1 --filter=blob:none \
		--no-checkout --branch "${refs%%,*}" "https://$repo.git" "$d" </dev/null >/dev/null 2>&1 || return 0
	GIT_TERMINAL_PROMPT=0 timeout 30 git -C "$d" show HEAD:hub-module.yaml 2>/dev/null </dev/null | head -c 65536 || true
}

# --- questions ---

INTERACTIVE=0

# ask <prompt> prints the prompt on the terminal and reads one line from it into ANSWER.
ask() {
	printf '%s' "$1" >/dev/tty
	IFS= read -r ANSWER </dev/tty || ANSWER=""
}

# pause <prompt> waits for Enter at one of the edge's prompts; it fails when the input ends (Ctrl-D, a closed
# terminal), which stops the wait as Ctrl-C does, instead of asking again and again.
pause() {
	printf '%s' "$1" >/dev/tty
	IFS= read -r ANSWER </dev/tty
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
OVERWRITE_DNS=0
PROXY_CA=""
YES=0
FORCE=0
ORIG_ARGS=() # this run's arguments, for the command that finishes an install

EXISTING=0
EXISTING_MODE=""
MODULE_LIST="" # "<entry>\t<name>" lines to install: the ones the person agreed to, and the pending ones
DECLINED=""    # "<entry>\t<name>" lines the person said no to
OLD_HUB=0      # the hub has no `hub admin module install`: the modules were only allowed
OPEN_UFW=0
HUB=""          # the checkout install.sh runs from
COMMIT=""       # the commit verified for REF
WORK=""         # mktemp -d, removed on exit
EDGE_DOWN=""    # why the hub is not reachable from outside; empty when it is
EDGE_HINT=""    # an argument the command that finishes the install needs (--overwrite-dns)
MODULES_OK=0    # official modules were installed, or were there already
FAILED=()       # "<name>: <error>" of each official module that did not install
SETUP_STATE=""  # link: the setup link was printed; superadmin: there is one already; else unknown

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
		--overwrite-dns) OVERWRITE_DNS=1; shift ;;
		--proxy-ca) PROXY_CA=${2:?--proxy-ca needs a file}; shift 2 ;;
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
	if [ -n "$PROXY_CA" ]; then
		if ! { [ -f "$PROXY_CA" ] && [ -r "$PROXY_CA" ] && grep -q -- '-----BEGIN CERTIFICATE-----' "$PROXY_CA"; }; then
			die "--proxy-ca $PROXY_CA is not a readable PEM certificate"
		fi
		PROXY_CA=$(cd "$(dirname "$PROXY_CA")" && pwd)/$(basename "$PROXY_CA")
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
	local version pretty cpu rc=0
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
	cpu=$(cpu_check "$ARCH" /proc/cpuinfo) || rc=$?
	case $rc in
	1) die "$cpu" ;;
	2) warn "$cpu" ;;
	esac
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

# probe_addrs prints this server's own global addresses but those of Docker's bridges (docker0, br-…, veth…), one a
# line: a reverse proxy listens on none of those, and the hub's firewall drops this server's own packets from the
# stack's subnets, so a probe there would only wait for its timeout.
probe_addrs() {
	ip -o addr show scope global 2>/dev/null |
		awk '$2 !~ /^(docker[0-9]*|br-[0-9a-f]+|veth.*|docker_gwbridge)(@.*)?$/ {sub(/\/.*/, "", $4); print $4}'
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
		# No record yet, or the stack's own tunnel answers for the host already: nothing to say.
		if [ -z "$addrs" ] || own_tunnel "$host" "$DIR/data/tunnel/tunnel.json"; then
			return 0
		fi
		if [ "$OVERWRITE_DNS" = 1 ]; then
			say "$host resolves to $addrs now; the tunnel replaces its DNS record with its own CNAME (--overwrite-dns)."
		elif [ "$INTERACTIVE" = 1 ]; then
			say "$host resolves to $addrs now. The tunnel points it at itself with a CNAME; if $host has a record" \
				"of its own in the zone, the installer asks before it replaces that."
		else
			say "$host resolves to $addrs now. The tunnel points it at itself with a CNAME; if $host has a record" \
				"of its own in the zone, connecting stops: then add --overwrite-dns to replace it."
		fi
		return 0
		;;
	proxy)
		[ -n "$addrs" ] || warn "$host does not resolve yet: point its DNS record at this server, where your reverse" \
			"proxy runs"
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
	if [ "$MODE" != tunnel ] && [ "$OVERWRITE_DNS" = 1 ]; then
		die "--overwrite-dns belongs to tunnel mode"
	fi
	if [ "$MODE" != proxy ] && [ -n "$PROXY_CA" ]; then
		die "--proxy-ca belongs to proxy mode"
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

# ask_modules offers the official modules this installer has not asked about yet (all of them on a first run): it
# shows each one's repo and what its manifest says it may do, then asks once whether to install them. The ones an
# earlier run accepted but could not install are installed again without asking (data/official-modules).
ask_modules() {
	local list entry name f caps manifest pending="" fresh=""
	[ "$MODULES" = 1 ] || return 0
	f=$(modules_state)
	if [ -f "$f" ]; then
		pending=$(awk -F'\t' '$3 == "pending" {print $1 "\t" $2}' "$f")
	fi
	if ! command -v curl >/dev/null; then
		warn "curl is missing: the official modules list is not read"
		list=""
	else
		step "The official modules list ($MODULES_URL)"
		if ! list=$(curl -fsSL --proto '=https' --tlsv1.2 --max-time 20 --max-filesize 65536 "$MODULES_URL" 2>&1); then
			warn "cannot read the official modules list (${list:0:200}); going on without it"
			list=""
		elif list=$(printf '%s\n' "$list" | parse_modules) && [ -z "$list" ]; then
			warn "the official modules list has no entries; going on without it"
		fi
	fi
	while IFS=$'\t' read -r entry name; do
		if [ -n "$entry" ] && [ -z "$(state_of "$entry")" ]; then
			fresh+="$entry"$'\t'"$name"$'\n'
		fi
	done <<<"$list"
	fresh=${fresh%$'\n'}
	if [ -n "$pending" ]; then
		say "Installing again what an earlier run accepted but could not install:" \
			"$(cut -f 2 <<<"$pending" | paste -sd, - | sed 's/,/, /g')."
		MODULE_LIST=$pending
	fi
	if [ -z "$fresh" ]; then
		[ -z "$list" ] || [ -n "$pending" ] || say "Every official module was offered by an earlier run: nothing new to ask."
		return 0
	fi
	say "Installing a module adds its repository to the allowlist, then builds and starts it. Its code runs on this"
	say "server with the hub's trust: accepting the official list means trusting its publisher with those repositories"
	say "(docs/INSTALL.md, \"Which repos\"). What each one declares (its egress is not enforced: docs/SECURITY.md):"
	while IFS=$'\t' read -r entry name; do
		manifest=$(module_manifest "$entry")
		if [ -n "$manifest" ]; then
			caps=$(manifest_caps <<<"$manifest")
		else
			caps="(its manifest cannot be read from here; the install shows what it declares)"
		fi
		printf '  %-24s %s\n  %-24s %s\n' "$name" "$entry" "" "$caps"
	done <<<"$fresh"
	if confirm "Install these modules (add them to the allowlist, build and start them)?" y; then
		MODULE_LIST=${MODULE_LIST:+$MODULE_LIST$'\n'}$fresh
	else
		DECLINED=$fresh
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

# --- the kernel ---

# Where systemd-modules-load reads the modules to load at boot; the tests point it elsewhere.
MODULES_LOAD=/etc/modules-load.d

# load_wireguard has the kernel load WireGuard now and at every boot, for the hub's tunnels (docs/INSTALL.md,
# "WireGuard for tunnels"): one line in modules-load.d and a modprobe. A kernel without the module changes nothing and
# only says so: the hub then shows tunnels as not available on this server. A module built into the kernel needs no
# line.
load_wireguard() {
	local conf=$MODULES_LOAD/family-hub-wireguard.conf info
	if ! info=$(modinfo wireguard 2>/dev/null); then
		say "WireGuard: this kernel has no wireguard module; the hub's tunnels will not be available on this server"
		return 0
	fi
	if grep -q '^filename:[[:space:]]*(builtin)' <<<"$info"; then
		say "WireGuard: built into the kernel"
		return 0
	fi
	if [ ! -e "$conf" ]; then
		mkdir -p "$MODULES_LOAD"
		printf '# Family Hub: WireGuard for the tunnels (docs/INSTALL.md)\nwireguard\n' >"$conf"
	fi
	if ! modprobe wireguard 2>/dev/null; then
		warn "modprobe wireguard failed; it is loaded at the next boot ($conf)"
		return 0
	fi
	say "WireGuard: loaded, and at every boot ($conf)"
}

# Where systemd-networkd reads drop-ins of its own configuration; the tests point it elsewhere.
NETWORKD_CONF=/etc/systemd/networkd.conf.d

# networkd_keep_foreign keeps systemd-networkd, when it manages this server's network, from deleting the tunnel
# daemon's ip rules and routes (ManageForeignRoutingPolicyRules= since systemd 249 and ManageForeignRoutes= since 246
# default to yes): a drop-in that networkd reads when it starts, which is when it deletes what it does not know. A
# reload does not read networkd.conf, and the installer never restarts networkd under a remote session; the daemon
# also puts back within 15 s whatever was deleted (docs/SECURITY.md, "Tunnels").
networkd_keep_foreign() {
	local v keys conf=$NETWORKD_CONF/family-hub.conf want
	command -v systemctl >/dev/null || return 0
	systemctl is-active --quiet systemd-networkd 2>/dev/null || return 0
	v=$(systemctl --version 2>/dev/null | sed -n '1s/^systemd \([0-9][0-9]*\).*/\1/p')
	if [[ ! $v =~ ^[0-9]+$ ]]; then
		warn "cannot read systemd's version: systemd-networkd may delete the tunnels' rules when it starts"
		return 0
	fi
	if ((v >= 249)); then
		keys=$'ManageForeignRoutingPolicyRules=no\nManageForeignRoutes=no'
	elif ((v >= 246)); then
		keys='ManageForeignRoutes=no'
	else
		say "systemd-networkd $v keeps no foreign rules apart: the tunnel daemon puts back what it deletes"
		return 0
	fi
	want="# Family Hub: the tunnel daemon's ip rules and routes are not networkd's to delete (docs/INSTALL.md)
[Network]
$keys"
	if [ -f "$conf" ] && [ "$(cat "$conf")" = "$want" ]; then
		return 0
	fi
	mkdir -p "$NETWORKD_CONF"
	printf '%s\n' "$want" >"$conf"
	say "systemd-networkd: keeps the tunnels' rules and routes from its next start ($conf)"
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

# caddy_https <host>: does Caddy answer the hub's /healthz over HTTPS on this server, with the certificate it got?
caddy_https() {
	local code
	local -a tls_args=()
	case "$(sed -n 's/^FH_CADDY_TLS=//p' "$DIR/.env" | tail -n 1)" in
	internal) tls_args=(--cacert "$DIR/data/caddy/data/caddy/pki/authorities/local/root.crt") ;;
	staging) tls_args=(--insecure) ;; # the staging CA is untrusted by design: only the answer is checked
	esac
	code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 --resolve "$1:443:127.0.0.1" \
		${tls_args[@]+"${tls_args[@]}"} "https://$1/healthz" 2>/dev/null || true)
	[ "$code" = 200 ]
}

# check_https (Caddy mode) waits up to two minutes for Caddy's certificate of the host. Caddy keeps trying by itself;
# someone at the terminal fixes the DNS or the ports and checks again ("press Enter"). With --yes, or when the person
# stops, EDGE_DOWN says why the hub is not reachable.
check_https() {
	local host i
	[ "$MODE" = caddy ] || return 0
	host=$(url_host "$PUBLIC_URL")
	step "Waiting for Caddy's certificate of $host"
	EDGE_DOWN="https://$host has no working certificate yet: Caddy keeps trying, but the DNS of $host must point at this"
	EDGE_DOWN+=" server and ports 80 and 443 must reach it from the internet (docker compose -f $DIR/compose.yml"
	EDGE_DOWN+=" logs caddy says why)"
	trap edge_interrupted INT
	for i in $(seq 1 40); do
		if caddy_https "$host"; then
			EDGE_DOWN=""
			trap interrupted INT
			say "https://$host answers with a valid certificate"
			return 0
		fi
		sleep 3
	done
	while [ "$INTERACTIVE" = 1 ]; do
		say ""
		say "$EDGE_DOWN."
		pause "Fix it, then press Enter to check again (Ctrl-C to stop): " || break
		if caddy_https "$host"; then
			EDGE_DOWN=""
			say "https://$host answers with a valid certificate"
			break
		fi
	done
	trap interrupted INT
}

# --- the edge: what makes the hub reachable from outside ---

# hub_port prints the stack's loopback port of the hub (proxy and Caddy mode).
hub_port() {
	local port
	port=$(sed -n 's/^FH_PORT=//p' "$DIR/.env" | tail -n 1)
	printf '%s\n' "${port:-$PORT}"
}

# unreachable says that the hub runs but cannot be reached from outside (EDGE_DOWN), and the one command that
# finishes the install.
unreachable() {
	say ""
	say "Family Hub runs on this server, but it is not reachable from outside: $EDGE_DOWN."
	say "So there is no setup link yet. Nothing is lost: to finish, run the same command again (it keeps everything"
	say "done so far, and does only what is missing):"
	say "  $(rerun_command "$EDGE_HINT")"
}

# edge_interrupted is the Ctrl-C of the edge's waits: the person stops, and is told how to finish.
edge_interrupted() {
	trap - INT
	say ""
	unreachable
	exit 1
}

# interrupted is the run's Ctrl-C everywhere else once the questions are answered: nothing is lost, and the same
# command finishes the job.
interrupted() {
	trap - INT
	say ""
	say "Stopped (Ctrl-C). Nothing is lost: to finish, run the same command again (it keeps everything done so far, and"
	say "does only what is missing):"
	say "  $(rerun_command "$EDGE_HINT")"
	exit 1
}

# modules_interrupted is the Ctrl-C of the official modules' installs: the hub runs, an install under way goes on in
# the hub, and the same command installs the rest and prints the setup link.
modules_interrupted() {
	trap - INT
	say ""
	say "Stopped (Ctrl-C) while the official modules were being installed. The hub runs, and an install that was under"
	say "way goes on in it. To install the rest and get the setup link, run the same command again:"
	say "  $(rerun_command)"
	exit 1
}

# tunnel_ready <host>: is the stack's tunnel set up for host? Its record names host (tunnel.json, as own_tunnel reads
# it), and its credentials and cloudflared's config.yml are there. The files decide, not the hub's status, which says
# nothing when the hub does not answer.
tunnel_ready() {
	local d=$DIR/data/tunnel
	own_tunnel "$1" "$d/tunnel.json" && [ -s "$d/credentials.json" ] && [ -s "$d/config.yml" ]
}

# tunnel_probe <host> asks for https://<host>/healthz through Cloudflare, as a browser would, and prints what is wrong:
# nothing when the hub answers, "unresolved" when the name does not resolve, neither with this server's resolver nor
# with Cloudflare's DNS over HTTPS (no cache of this network sits in front of that one), and "challenged" when
# Cloudflare answers with a challenge (the zone's bot protection) instead of passing the request on.
tunnel_probe() {
	local host=$1 code rc=0 msg
	: >"$WORK/tunnel.hdr"
	code=$(curl -sS -o /dev/null -D "$WORK/tunnel.hdr" -w '%{http_code}' --max-time 10 "https://$host/healthz" \
		2>"$WORK/tunnel.err") || rc=$?
	if [ "$rc" = 6 ]; then
		rc=0
		code=$(curl -sS -o /dev/null -D "$WORK/tunnel.hdr" -w '%{http_code}' --max-time 10 \
			--doh-url https://1.1.1.1/dns-query "https://$host/healthz" 2>"$WORK/tunnel.err") || rc=$?
	fi
	if [ "$rc" = 0 ] && [ "$code" != 200 ] && grep -qi '^cf-mitigated: *challenge' "$WORK/tunnel.hdr"; then
		say challenged
		return 0
	fi
	case $rc in
	0)
		case $code in
		200) ;;
		530) say "Cloudflare reaches no cloudflared of the tunnel (HTTP 530)" ;;
		502 | 503 | 504) say "the tunnel does not reach the hub (HTTP $code)" ;;
		*) say "HTTP $code instead of the hub's 200" ;;
		esac
		;;
	2 | 4 | 6 | 48) say unresolved ;; # 2, 4, 48: a curl without DNS over HTTPS
	*)
		msg=$(grep -m 1 . "$WORK/tunnel.err" | sed 's/^curl: ([0-9]*) //' | cut -c 1-200 | clean || true)
		say "$(trim "$msg")"
		;;
	esac
}

# check_tunnel <host> <new|rerun> checks that https://<host>/healthz reaches the hub end to end: Cloudflare's edge, the
# tunnel, cloudflared. On a re-run cloudflared may run without being registered (port 7844 blocked, a restart loop):
# a failed check restarts it and waits for its registration, as a new connect does, then checks again. EDGE_DOWN says
# why when it still fails. Right after a new connect a name this server cannot resolve proves nothing (its resolver
# may remember that the name had no record minutes ago), and neither does a challenge of the zone's bot protection:
# cloudflared's registration decides then.
check_tunnel() {
	local host=$1 why i
	if [ "$2" = rerun ]; then
		why=$(tunnel_probe "$host")
		if [ -z "$why" ]; then
			say "https://$host answers through the tunnel."
			return 0
		fi
		say "https://$host does not answer through the tunnel (${why/#unresolved/it does not resolve}): restarting cloudflared."
	fi
	wait_connector
	[ -z "$EDGE_DOWN" ] || return 0
	EDGE_DOWN="https://$host does not answer through the tunnel yet"
	trap edge_interrupted INT
	for i in $(seq 1 15); do
		why=$(tunnel_probe "$host")
		if [ -z "$why" ] || [ "$why" = unresolved ] || [ "$why" = challenged ]; then
			break
		fi
		sleep 2
	done
	trap interrupted INT
	case $why in
	'')
		EDGE_DOWN=""
		say "https://$host answers through the tunnel."
		;;
	challenged)
		EDGE_DOWN=""
		say "Cloudflare answers https://$host with a challenge (the zone's bot protection), so the hub was not checked" \
			"through it; cloudflared is connected. If an assistant cannot connect, add the WAF skip rule" \
			"(docs/INSTALL.md, \"Cloudflare rules\")."
		;;
	unresolved)
		if [ "$2" = new ]; then
			EDGE_DOWN=""
			say "$host does not resolve on this server yet (its resolver may remember that it had no record), so it" \
				"was not checked from here; cloudflared is connected: open https://$host on your phone."
		else
			EDGE_DOWN="$host does not resolve, here nor with Cloudflare's DNS: its CNAME to the tunnel is gone (docker"
			EDGE_DOWN+=" compose exec hub hub admin cloudflare connect --hostname $host points it at the tunnel again)"
		fi
		;;
	*) EDGE_DOWN="https://$host does not answer through the tunnel: $why" ;;
	esac
}

# connect_tunnel (tunnel mode) connects the hub's Cloudflare Tunnel with `hub admin cloudflare connect`, which prints
# a link to authorize Cloudflare. cloudflared waits for that only several minutes: a link that expires unused gets a
# fresh one while someone is at the terminal ("press Enter"), and so does a host whose DNS record the person lets the
# tunnel replace. With --yes, or when the person stops, EDGE_DOWN says why the hub is not reachable.
connect_tunnel() {
	local host rc err
	local -a args
	[ "$MODE" = tunnel ] || return 0
	host=$(url_host "$PUBLIC_URL")
	if tunnel_ready "$host"; then
		say "The Cloudflare Tunnel of $host is set up."
		check_tunnel "$host" rerun
		return 0
	fi
	args=(--hostname "$host")
	[ "$OVERWRITE_DNS" = 0 ] || args+=(--overwrite-dns)
	EDGE_DOWN="the Cloudflare Tunnel of $host is not connected"
	trap edge_interrupted INT
	while :; do
		step "Cloudflare Tunnel: open the link below in a browser signed in to Cloudflare and pick the zone of $host"
		rc=0
		dc exec -T hub hub admin cloudflare connect "${args[@]}" </dev/null 2>"$WORK/connect.err" || rc=$?
		[ "$rc" != 0 ] || break
		err=$(grep . "$WORK/connect.err" | clean || true)
		[ -z "$err" ] || printf '%s\n' "$err" >&2
		err=$(sed -n 's/^hub admin cloudflare connect: //p' <<<"$err" | tail -n 1)
		if grep -q 'authorization did not complete' <<<"$err"; then
			EDGE_DOWN="the Cloudflare Tunnel of $host is not connected: Cloudflare was not authorized while the link worked"
			[ "$INTERACTIVE" = 1 ] || break
			say ""
			say "The link expired before Cloudflare was authorized."
			pause "Press Enter for a new link, Ctrl-C to stop: " || break
		elif grep -q 'already has a DNS record' <<<"$err"; then
			EDGE_DOWN="the Cloudflare Tunnel of $host is not connected: $host has a DNS record of its own, and the"
			EDGE_DOWN+=" tunnel was not allowed to replace it"
			EDGE_HINT=--overwrite-dns
			[ "$INTERACTIVE" = 1 ] || break
			say ""
			confirm "$host has a DNS record of its own. Replace it with the tunnel's (with a new authorization link)?" n ||
				break
			args+=(--overwrite-dns)
			EDGE_HINT=""
		else
			EDGE_DOWN="the Cloudflare Tunnel of $host is not connected: ${err:-the connect failed}"
			[ "$INTERACTIVE" = 1 ] || break
			say ""
			pause "Press Enter to try again, Ctrl-C to stop: " || break
		fi
	done
	trap interrupted INT
	[ "$rc" = 0 ] || return 0
	EDGE_DOWN=""
	check_tunnel "$host" new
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

# wait_connector (re)starts cloudflared on the tunnel and waits, for a minute at most, until it has registered with
# Cloudflare's edge ("Registered tunnel connection" in its log); otherwise EDGE_DOWN says so.
wait_connector() {
	local i since out
	since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	if ! dc restart cloudflared; then
		EDGE_DOWN="the tunnel is set up, but cloudflared did not start (docker compose -f $DIR/compose.yml logs cloudflared)"
		return 0
	fi
	EDGE_DOWN="the tunnel is set up, but cloudflared has not connected to Cloudflare yet"
	trap edge_interrupted INT
	for i in $(seq 1 30); do
		out=$(dc logs --no-color --since "$since" cloudflared 2>&1 || true)
		if grep -q 'Registered tunnel connection' <<<"$out"; then
			trap interrupted INT
			EDGE_DOWN=""
			say "cloudflared is connected to Cloudflare."
			return 0
		fi
		sleep 2
	done
	trap interrupted INT
	EDGE_DOWN="the tunnel is set up, but cloudflared has not connected to Cloudflare within a minute (docker compose -f"
	EDGE_DOWN+=" $DIR/compose.yml logs cloudflared says why)"
}

# proxy_probe <host> <public port> <hub port> asks the reverse proxy on this server for https://<host>/healthz, as a
# browser would (the system's certificates, and --proxy-ca's; the host's name), and prints what is wrong; nothing when
# the hub answers. It asks 127.0.0.1 first, then, when nothing listens there, each of this server's own addresses but
# Docker's (probe_addrs: a proxy may listen on one alone). Never the host's public DNS: that may point at another
# server, whose answer would say nothing about this one.
proxy_probe() {
	local host=$1 pport=$2 port=$3 url addr code rc=0 first="" msg
	local -a ca=()
	url="https://$host/healthz"
	[ "$pport" = 443 ] || url="https://$host:$pport/healthz"
	if [ -n "$PROXY_CA" ]; then
		cat /etc/ssl/certs/ca-certificates.crt "$PROXY_CA" >"$WORK/proxy-ca.pem" 2>/dev/null ||
			cp "$PROXY_CA" "$WORK/proxy-ca.pem"
		ca=(--cacert "$WORK/proxy-ca.pem")
	fi
	for addr in 127.0.0.1 $(probe_addrs); do
		[[ $addr != *:* ]] || addr="[$addr]"
		rc=0
		code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 10 ${ca[@]+"${ca[@]}"} \
			--resolve "$host:$pport:$addr" "$url" 2>"$WORK/probe.err") || rc=$?
		if [ -z "$first" ]; then
			first="$rc $code"
			cp "$WORK/probe.err" "$WORK/probe.first"
		fi
		[ "$rc" = 7 ] || break
	done
	if [ "$rc" = 7 ]; then # nothing listens anywhere: the first answer says it
		rc=${first%% *} code=${first#* }
		mv "$WORK/probe.first" "$WORK/probe.err"
	fi
	# curl's first line says it; the rest is a lecture (curl 8: "More details here: ...").
	msg=$(grep -m 1 . "$WORK/probe.err" | sed 's/^curl: ([0-9]*) //' | cut -c 1-200 | clean || true)
	proxy_diagnosis "$rc" "$code" "$(trim "$msg")" "$host" "$pport" "$port"
}

# proxy_guide <host> <public port> <hub port> says what the person's reverse proxy must do, with ready-made nginx and
# Caddy configurations.
proxy_guide() {
	local host=$1 pport=$2 port=$3 site=$1 origin=https://$1
	if [ "$pport" != 443 ]; then
		site=$host:$pport origin=https://$host:$pport
	fi
	cat <<EOF

Your reverse proxy on this server serves $origin and forwards everything to the hub on 127.0.0.1:$port:
  - it terminates TLS for $host on port $pport, with a certificate issued for $host;
  - it sets X-Forwarded-For to the client's own address, replacing whatever the client sent, and
    X-Forwarded-Proto to https;
  - it neither buffers nor compresses /mcp/ (the assistants' event streams);
  - it passes WebSocket upgrades through (the Upgrade and Connection headers: live sessions' viewers);
  - it allows a request and its answer to run for up to 1 hour (tools may stream for minutes), and bodies of 2 MB.

nginx: a map and a server block of their own, e.g. /etc/nginx/conf.d/family-hub.conf (put your certificate's paths in):

map \$http_upgrade \$connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen $pport ssl;
    listen [::]:$pport ssl;
    server_name $host;
    ssl_certificate     /etc/letsencrypt/live/$host/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/$host/privkey.pem;
    client_max_body_size 2m;

    location / {
        proxy_pass http://127.0.0.1:$port;
        proxy_http_version 1.1;
        proxy_set_header Host \$host;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection \$connection_upgrade;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_buffering off;
        proxy_request_buffering off;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
        gzip off;
    }
}

Caddy: in its Caddyfile (it gets and renews the certificate of $host by itself, and sets both headers):

$site {
	reverse_proxy 127.0.0.1:$port {
		flush_interval -1
	}
}

HAProxy and the details: docs/INSTALL.md, "Proxy mode".
EOF
}

# check_proxy (proxy mode) checks that https://<host> reaches the hub through the person's reverse proxy, and says
# exactly what to fix when it does not; someone at the terminal fixes it and checks again ("press Enter"). With --yes,
# or when the person stops, EDGE_DOWN says why the hub is not reachable. A first install shows the proxy's
# requirements and configurations in any case: the probe cannot see a header or a buffer.
check_proxy() {
	local host pport port why
	[ "$MODE" = proxy ] || return 0
	host=$(url_host "$PUBLIC_URL")
	pport=$(url_port "$PUBLIC_URL")
	pport=${pport:-443}
	port=$(hub_port)
	step "Your reverse proxy: $PUBLIC_URL"
	why=$(proxy_probe "$host" "$pport" "$port")
	if [ -n "$why" ] || [ "$EXISTING" = 0 ]; then
		proxy_guide "$host" "$pport" "$port"
	fi
	trap edge_interrupted INT
	while [ -n "$why" ]; do
		EDGE_DOWN="$PUBLIC_URL does not answer through your reverse proxy: $why"
		say ""
		say "$PUBLIC_URL does not answer through your reverse proxy yet: $why."
		[ "$INTERACTIVE" = 1 ] || break
		pause "Set it up as above, then press Enter to check again (Ctrl-C to stop): " || break
		why=$(proxy_probe "$host" "$pport" "$port")
	done
	trap interrupted INT
	[ -z "$why" ] || return 0
	EDGE_DOWN=""
	say "$PUBLIC_URL answers through your reverse proxy."
}

# --- the official modules ---

# add_modules records the person's answer (data/official-modules), adds the official modules to install to the
# allowlist, then installs them. A repo the allowlist holds with other refs already (an earlier list, or allowed by
# hand) goes on to the install, whose plan holds the ref to the allowlist's.
add_modules() {
	local entry name out
	local -a allowed=()
	while IFS=$'\t' read -r entry name; do
		[ -z "$entry" ] || set_state "$entry" "$name" declined
	done <<<"$DECLINED"
	[ -n "$MODULE_LIST" ] || return 0
	step "Adding the official modules to the allowlist"
	while IFS=$'\t' read -r entry name; do
		[ -n "$entry" ] || continue
		set_state "$entry" "$name" pending
		if out=$(dc exec -T deployer deployer allow add "$entry" 2>&1 </dev/null); then
			say "  $name: $(clean <<<"${out:-added}")"
			allowed+=("$entry"$'\t'"$name")
		elif grep -q ' is already allowed as ' <<<"$out"; then
			say "  $name: allowed already, as $(sed -n 's/.* is already allowed as \([^;]*\).*/\1/p' <<<"$out" | head -n 1 | clean)"
			allowed+=("$entry"$'\t'"$name")
		else
			out=$(clean <<<"$out")
			warn "$name ($entry) was not added: $out"
			FAILED+=("$name: not added to the allowlist: $out")
		fi
	done <<<"$MODULE_LIST"
	if ((${#allowed[@]} > 0)); then
		install_modules "${allowed[@]}"
	fi
}

# wait_deployer waits, for two minutes at most, until the hub reaches the deployer.
wait_deployer() {
	local i
	for i in $(seq 1 40); do
		if grep -q '^deployer  *ok' <<<"$(hub_status)"; then
			return 0
		fi
		sleep 3
	done
	return 1
}

# install_modules installs the modules given as "<entry><TAB><name>", one at a time, with the hub's own
# `hub admin module install` (what Admin → Install a module does), which reports each step and waits until the module
# runs. --if-missing leaves a module that is there already as it is, so a run of the installer again installs only
# what is missing. A module that fails is named with its error in FAILED, and the next one goes on.
install_modules() {
	local item entry name src n=0 rc err help
	if ! wait_deployer; then
		for item in "$@"; do
			FAILED+=("${item#*$'\t'}: not installed, the hub cannot reach the deployer (docker compose logs deployer)")
		done
		return 0
	fi
	# A stack whose src/ predates `hub admin module install` (this installer does not upgrade src/) gets its modules
	# allowed only; they stay pending, for a run after the upgrade.
	help=$(dc exec -T hub hub admin help 2>/dev/null </dev/null || true)
	if [ -n "$help" ] && ! grep -q 'module install' <<<"$help"; then
		OLD_HUB=1
		say ""
		say "This hub ($(git -C "$DIR/src" describe --tags --always 2>/dev/null || echo 'its version')) predates \`hub" \
			"admin module install\`: the official modules are on its allowlist, but not installed. Upgrade it" \
			"(docs/INSTALL.md, \"Upgrades\") and run this again, or install them in Admin, Install a module."
		return 0
	fi
	step "Installing the official modules, one at a time (the first build of each takes a few minutes)"
	trap modules_interrupted INT
	for item in "$@"; do
		n=$((n + 1))
		entry=${item%%$'\t'*} name=${item#*$'\t'}
		src=$(module_source "$entry")
		say ""
		say "[$n/$#] $name ($src)"
		rc=0
		dc exec -T hub hub admin module install --if-missing "$src" </dev/null 2>"$WORK/module.err" || rc=$?
		if [ "$rc" = 0 ]; then
			MODULES_OK=1
			set_state "$entry" "$name" installed
			continue
		fi
		err=$(grep . "$WORK/module.err" | clean || true)
		[ -z "$err" ] || printf '%s\n' "$err" >&2
		err=$(sed -n 's/^hub admin module install: //p' <<<"$err" | tail -n 1)
		[ -n "$err" ] || err=$(grep . "$WORK/module.err" | clean | tail -n 1 || true)
		case $err in
		"$name "*) FAILED+=("$err") ;; # the hub's words name the module already
		*) FAILED+=("$name: ${err:-the install failed}") ;;
		esac
	done
	trap interrupted INT
}

# modules_failed names the official modules that did not install and says how to try again; it returns 1 when
# there are none.
modules_failed() {
	local f
	((${#FAILED[@]} > 0)) || return 1
	say ""
	say "Not every official module was installed:"
	for f in "${FAILED[@]}"; do
		say "  - $f"
	done
	say "The hub works without them. To try again, run the same command again (it installs only what is missing):"
	say "  $(rerun_command)"
	say "or install them yourself in Admin, Install a module."
	return 0
}

# --- the end ---

setup_link() {
	local rc=0
	local status
	status=$(hub_status)
	if grep -q '^superadmin  *set' <<<"$status"; then
		SETUP_STATE="superadmin"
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
	if [ "$rc" = 0 ]; then
		SETUP_STATE="link"
	else
		warn "no setup link: run docker compose exec hub hub admin setup-link from $DIR"
	fi
}

next_steps() {
	local n=1
	say ""
	say "Family Hub is installed in $DIR ($PUBLIC_URL, $MODE mode)."
	say ""
	say "Next:"
	case $SETUP_STATE in
	link)
		say "  $n. Open the setup link above on your phone (or scan the QR code) and make the first passkey. The link"
		say "     works once, for 15 minutes; a new one: cd $DIR && docker compose exec hub hub admin setup-link"
		;;
	superadmin)
		say "  $n. Sign in at $PUBLIC_URL with your passkey."
		;;
	*)
		say "  $n. The link for your first passkey: cd $DIR && docker compose exec hub hub admin setup-link"
		;;
	esac
	n=$((n + 1))
	if [ "$MODULES_OK" = 1 ]; then
		say "  $n. Sign in, open Admin and each module: under Access, Who can use it, pick the families (yours too; a new"
		say "     module is open to none). Then Family, Services: switch it on and connect it from ChatGPT or Claude"
		say "     with the address shown there. A module that declares secrets said so above (Admin, the module, Secrets)."
	elif [ "$OLD_HUB" = 1 ]; then
		say "  $n. The official modules are allowed, not installed: upgrade the hub (docs/INSTALL.md, \"Upgrades\") and"
		say "     run this installer again, or install each in Admin, Install a module. Under Access, Who can use it,"
		say "     pick your family; then Family, Services: switch it on and connect it from ChatGPT or Claude."
	else
		say "  $n. Sign in, open Admin, Install a module: pick an allowed repository and install it, and under Access,"
		say "     Who can use it, pick your family. Then Family, Services: switch it on and connect it from ChatGPT or"
		say "     Claude with the address shown there."
	fi
	n=$((n + 1))
	say "  $n. Everything at a glance: cd $DIR && docker compose exec hub hub admin status"
	say ""
	say "The guide: https://github.com/devXpro/family-hub/blob/main/docs/INSTALL.md"
}

cleanup() {
	if [ -n "$WORK" ] && [ -d "$WORK" ]; then
		rm -rf -- "$WORK"
	fi
}

main() {
	if (($# > 0)); then
		ORIG_ARGS=("$@")
	fi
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
	trap interrupted INT
	preflight_resources
	preflight_ports
	check_dns
	ensure_docker
	load_wireguard
	networkd_keep_foreign
	fetch_hub
	run_install
	open_firewall
	start_stack
	wait_hub
	check_https
	connect_tunnel
	check_proxy
	if [ -n "$EDGE_DOWN" ]; then
		unreachable
		exit 1
	fi
	add_modules
	setup_link
	next_steps
	if modules_failed; then
		exit 1
	fi
}

# Sourced by the tests: functions only. Run (a file or a pipe into bash): main.
if [[ ${BASH_SOURCE[0]:-$0} == "$0" ]]; then
	main "$@"
fi
