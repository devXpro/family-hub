#!/usr/bin/env bash
# Installs the Family Hub stack into one folder (docs/INSTALL.md):
#
#   <dir>/compose.yml   includes src/deploy/compose.yml (and compose.proxy.yml in proxy mode, both it and
#                       compose.caddy.yml in Caddy mode)
#   <dir>/.env          settings and the Mongo passwords (0600)
#   <dir>/src/          this repo at its latest release tag vX.Y.Z (or --ref), cloned with the GitHub token if any
#   <dir>/data/         all state: hub keys, Mongo, tunnel, deployer, modules, Caddy's certificates
#   <dir>/run/          the deployer's socket
#
# Run it as root on the server. It is safe to run again: existing secrets, keys and data are kept.
#
#   sudo ./install.sh --public-url https://hub.example.com --token-file /root/fh-github-token
#   sudo ./install.sh --public-url https://hub.example.com --proxy --port 8080   (own reverse proxy)
#   sudo ./install.sh --public-url https://hub.example.com --caddy               (Caddy with Let's Encrypt)
#
# deploy/get.sh is the one-command installer around it: preflight, Docker, the questions, then this script.
set -euo pipefail

usage() {
	cat <<'EOF'
usage: install.sh --public-url https://<host> [options]

  --dir <path>         the stack folder (default /opt/family-hub)
  --repo <url>         the hub's repo (default https://github.com/devXpro/family-hub.git)
  --ref <branch|tag>   what to check out (default: the latest release tag vX.Y.Z)
  --token-file <path>  optional GitHub token for private repos (or FH_GITHUB_TOKEN): fine-grained, Contents read-only
  --src <path>         copy this local checkout into src/ instead of cloning
  --proxy              own reverse proxy instead of Cloudflare Tunnel: publish 127.0.0.1:<port>
  --caddy              Caddy mode: proxy mode plus Caddy on ports 80 and 443 with automatic HTTPS
  --acme-email <addr>  Caddy mode: the e-mail of the ACME account (optional)
  --caddy-tls <how>    Caddy mode: acme (Let's Encrypt, the default), staging (Let's Encrypt's staging CA) or
                       internal (Caddy's own CA); the last two only for tests
  --port <n>           the loopback port in proxy and Caddy mode (default 8080)
  --no-up              prepare everything, but do not run docker compose up
  --no-chown           do not change owners (development only; the stack expects them on a server)
  --no-next            do not print the next steps (get.sh does them itself)
EOF
}

die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

DIR=/opt/family-hub
REPO=https://github.com/devXpro/family-hub.git
REF=""
TOKEN_FILE=""
SRC=""
PUBLIC_URL=""
PROXY=0
CADDY=0
ACME_EMAIL=""
CADDY_TLS=acme
PORT=8080
UP=1
NEXT=1
CHOWN=1

# The ids the images run as: the hub (and cloudflared) as 10001, mongod as 999.
HUB_UID=10001
HUB_GID=10001
MONGO_UID=999

while [ $# -gt 0 ]; do
	case "$1" in
	--dir) DIR=${2:?--dir needs a path}; shift 2 ;;
	--repo) REPO=${2:?--repo needs a URL}; shift 2 ;;
	--ref) REF=${2:?--ref needs a branch or tag}; shift 2 ;;
	--token-file) TOKEN_FILE=${2:?--token-file needs a path}; shift 2 ;;
	--src) SRC=${2:?--src needs a path}; shift 2 ;;
	--public-url) PUBLIC_URL=${2:?--public-url needs a URL}; shift 2 ;;
	--proxy) PROXY=1; shift ;;
	--caddy) CADDY=1; PROXY=1; shift ;;
	--acme-email) ACME_EMAIL=${2:?--acme-email needs an address}; shift 2 ;;
	--caddy-tls) CADDY_TLS=${2:?--caddy-tls needs acme, staging or internal}; shift 2 ;;
	--port) PORT=${2:?--port needs a number}; shift 2 ;;
	--no-up) UP=0; shift ;;
	--no-chown) CHOWN=0; shift ;;
	--no-next) NEXT=0; shift ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; exit 2 ;;
	esac
done

[[ $PUBLIC_URL =~ ^https://[a-z0-9.-]+(:[0-9]+)?$ ]] || die "--public-url must be https://<host>, lower case, no path"
[[ $PORT =~ ^[0-9]+$ ]] || die "--port must be a number"
if [ "$CADDY" = 1 ]; then
	# Caddy's certificate is for port 443, and the values reach the Caddyfile as tokens: nothing but a plain address.
	[[ $PUBLIC_URL =~ ^https://[a-z0-9.-]+$ ]] || die "Caddy mode serves port 443: --public-url must be https://<host> without a port"
	[[ $CADDY_TLS =~ ^(acme|staging|internal)$ ]] || die "--caddy-tls must be acme, staging or internal"
	if [ -n "$ACME_EMAIL" ]; then
		[[ $ACME_EMAIL =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || die "--acme-email is not an e-mail address"
		[ "$CADDY_TLS" = acme ] || die "--acme-email goes with --caddy-tls acme only"
		CADDY_TLS=acme-email
	fi
elif [ -n "$ACME_EMAIL" ] || [ "$CADDY_TLS" != acme ]; then
	die "--acme-email and --caddy-tls belong to Caddy mode (--caddy)"
fi
[[ $DIR = /* ]] || die "--dir must be an absolute path"
if [ "$CHOWN" = 1 ] && [ "$(id -u)" -ne 0 ]; then
	die "run as root (sudo): the data folders must belong to the containers' users"
fi
command -v docker >/dev/null || die "docker is not installed"
docker compose version >/dev/null 2>&1 || die "the docker compose plugin is missing"
# Docker 28.0.2 or later: it drops packets for a container's address that do not come in through the container's own
# network, which the firewall counts on (docs/SECURITY.md).
DOCKER_VERSION=$(docker version --format '{{.Server.Version}}' 2>/dev/null) || die "cannot reach the Docker daemon"
[[ $DOCKER_VERSION =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]] || die "cannot read the Docker version: '$DOCKER_VERSION'"
MAJOR=$((10#${BASH_REMATCH[1]})) MINOR=$((10#${BASH_REMATCH[2]})) PATCH=$((10#${BASH_REMATCH[3]}))
if ((MAJOR < 28 || (MAJOR == 28 && MINOR == 0 && PATCH < 2))); then
	die "Docker $DOCKER_VERSION is too old: Family Hub needs Docker 28.0.2 or later (docs/INSTALL.md)"
fi

# remote_git runs git with the token, when there is one, as an HTTP header for github.com: never in a URL, the
# process list or a file.
remote_git() {
	if [ -n "$TOKEN" ]; then
		GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.https://github.com/.extraHeader \
			GIT_CONFIG_VALUE_0="Authorization: Basic $(printf 'x-access-token:%s' "$TOKEN" | base64 | tr -d '\n')" \
			git "$@"
	else
		git "$@"
	fi
}

# latest_release prints the newest release tag vX.Y.Z of $REPO, or nothing when it has none.
latest_release() {
	remote_git ls-remote --tags --refs "$REPO" 'refs/tags/v*' |
		sed -n 's|^[0-9a-f]*[[:space:]][[:space:]]*refs/tags/\(v[0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\)$|\1|p' |
		sort -t . -k 1.2,1n -k 2,2n -k 3,3n | tail -n 1
}

# random_hex <bytes> prints that many random bytes as hex.
random_hex() {
	head -c "$1" /dev/urandom | od -An -tx1 | tr -d ' \n'
}

# own <uid:gid> <mode> <path…> sets owner (unless --no-chown) and mode.
own() {
	local owner=$1 mode=$2
	shift 2
	if [ "$CHOWN" = 1 ]; then
		chown "$owner" "$@"
	fi
	chmod "$mode" "$@"
}

# as_owner <uid:gid> <dir> <command…> runs the command in <dir>, a folder that user owns, as that user (as the
# caller under --no-chown). Files inside such a folder are written and chmodded this way, never by root: a link
# planted there then leads only where that user could write anyway. The command's paths are relative to <dir>, so
# the root-only stack folder above it is no obstacle.
as_owner() {
	local uid=${1%%:*} gid=${1##*:} dir=$2
	shift 2
	(
		cd "$dir"
		if [ "$CHOWN" = 1 ]; then
			exec setpriv --reuid="$uid" --regid="$gid" --clear-groups -- "$@"
		fi
		exec "$@"
	)
}

# owned_file <uid:gid> <dir> <name> <mode> writes stdin to <dir>/<name> as that user unless the file exists, then
# sets its mode as that user. A symlink there is refused: the stack never makes one. An existing file is given back
# to that user with chown -h, which never follows a link.
owned_file() {
	local owner=$1 dir=$2 name=$3 mode=$4
	[ ! -L "$dir/$name" ] || die "$dir/$name is a symlink, which the stack never makes: remove it and run again"
	if [ -e "$dir/$name" ]; then
		cat >/dev/null
		if [ "$CHOWN" = 1 ]; then
			chown -h "$owner" "$dir/$name"
		fi
	else
		# shellcheck disable=SC2016 # expanded by that sh; set -C never writes through a link made meanwhile
		as_owner "$owner" "$dir" sh -c 'umask 077 && set -C && cat >"$1"' sh "$name"
		echo "wrote ${dir#"$DIR"/}/$name"
	fi
	as_owner "$owner" "$dir" chmod "$mode" "$name"
}

if [ "$CHOWN" = 1 ]; then
	command -v setpriv >/dev/null || die "setpriv is missing (util-linux): the files in the containers' folders are written as their users"
fi

umask 077
mkdir -p "$DIR"

# --- the token ---
TOKEN=${FH_GITHUB_TOKEN:-}
if [ -n "$TOKEN_FILE" ]; then
	TOKEN=$(tr -d ' \r\n' <"$TOKEN_FILE")
fi

# --- src/ ---
if [ -e "$DIR/src" ]; then
	echo "src/ exists: kept (to upgrade, check out a newer release tag: docs/INSTALL.md, \"Upgrades\")"
elif [ -n "$SRC" ]; then
	[ -f "$SRC/deploy/compose.yml" ] || die "--src $SRC is not a family-hub checkout"
	mkdir -p "$DIR/src"
	tar -C "$SRC" --exclude=./.git --exclude='./web/node_modules' --exclude=./data --exclude=./run \
		--exclude='./bin' -cf - . | tar -C "$DIR/src" -xf -
	echo "copied $SRC into src/"
else
	command -v git >/dev/null || die "git is not installed"
	if [ -z "$REF" ]; then
		REF=$(latest_release) || die "cannot list the release tags of $REPO"
		[ -n "$REF" ] || die "$REPO has no release tag vX.Y.Z: pass --ref <branch|tag>"
	fi
	echo "cloning $REPO ($REF) into src/"
	remote_git -c advice.detachedHead=false clone --quiet --branch "$REF" "$REPO" "$DIR/src"
	# Later fetches read the token from data/deployer/github-token, relative to the repo, so the folder can move.
	# shellcheck disable=SC2016 # expanded by git's shell when it runs the helper
	git -C "$DIR/src" config credential.https://github.com.helper \
		'!f() { test "$1" = get || exit 0; t="$(git rev-parse --show-toplevel)/../data/deployer/github-token"; test -r "$t" || exit 0; printf "username=x-access-token\npassword=%s\n" "$(cat "$t")"; }; f'
fi
# src/ holds code, not secrets, and containers read files from it (Mongo runs its init script as uid 999), so it
# must be readable by everyone whatever the umask of the clone or the copy: under this script's umask 077 a clone was
# root-only and Mongo never created the hub's user. Running the script again fixes such a clone.
chmod -R go+rX "$DIR/src"

# --- data/ and run/ ---
mkdir -p "$DIR/data/hub" "$DIR/data/tunnel" "$DIR/data/mongo" "$DIR/data/mongo-key" "$DIR/data/deployer" \
	"$DIR/data/modules" "$DIR/run"
own "$HUB_UID:$HUB_GID" 0700 "$DIR/data/hub" "$DIR/data/tunnel"
own "$MONGO_UID:$MONGO_UID" 0700 "$DIR/data/mongo" "$DIR/data/mongo-key"
own 0:0 0700 "$DIR/data/deployer"
own 0:0 0755 "$DIR/data" "$DIR/data/modules"
own "0:$HUB_GID" 0750 "$DIR/run" # the hub reaches the deployer's socket through its group
if [ "$CADDY" = 1 ]; then
	mkdir -p "$DIR/data/caddy/data" "$DIR/data/caddy/config"
	own 0:0 0700 "$DIR/data/caddy" "$DIR/data/caddy/data" "$DIR/data/caddy/config" # Caddy runs as root
fi

if [ -n "$TOKEN" ]; then
	printf '%s\n' "$TOKEN" >"$DIR/data/deployer/github-token"
	own 0:0 0600 "$DIR/data/deployer/github-token"
fi

# --- secrets ---
if [ -f "$DIR/.env" ]; then
	echo ".env exists: kept"
	HUB_PW=$(sed -n 's/^FH_MONGO_HUB_PASSWORD=//p' "$DIR/.env")
	[ -n "$HUB_PW" ] || die ".env has no FH_MONGO_HUB_PASSWORD"
else
	HUB_PW=$(random_hex 24)
	CLIENT_IP=cf-connecting-ip
	if [ "$PROXY" = 1 ]; then
		CLIENT_IP=x-forwarded-for
	fi
	cat >"$DIR/.env" <<EOF
# Written by install.sh; see src/deploy/.env.example. Holds secrets: keep it 0600 and never share it.
FH_PUBLIC_URL=$PUBLIC_URL
FH_CLIENT_IP=$CLIENT_IP
FH_PORT=$PORT
FH_LOG_LEVEL=info
FH_SOCKET_GID=$HUB_GID
FH_MONGO_ROOT_PASSWORD=$(random_hex 24)
FH_MONGO_HUB_PASSWORD=$HUB_PW
EOF
	if [ "$CADDY" = 1 ]; then
		cat >>"$DIR/.env" <<EOF
# Caddy mode: acme (Let's Encrypt), acme-email (the same, with FH_ACME_EMAIL as the account's contact), staging or
# internal (tests only). src/deploy/caddy/Caddyfile.
FH_CADDY_TLS=$CADDY_TLS
FH_ACME_EMAIL=$ACME_EMAIL
EOF
	fi
	chmod 0600 "$DIR/.env"
	echo "wrote .env with new Mongo passwords"
fi
# The Mongo replica-set keyfile and the hub's connection string, each written by the user that owns its folder.
head -c 756 /dev/urandom | base64 | tr -d '\n' |
	owned_file "$MONGO_UID:$MONGO_UID" "$DIR/data/mongo-key" keyfile 0400
printf 'mongodb://hub:%s@mongo:27017/familyhub?replicaSet=rs0&authSource=familyhub\n' "$HUB_PW" |
	owned_file "$HUB_UID:$HUB_GID" "$DIR/data/hub" mongo.uri 0600

# --- compose.yml ---
PROXY_LINE="      # - src/deploy/compose.proxy.yml   # proxy mode (and Caddy mode, with the next line)"
CADDY_LINE="      # - src/deploy/compose.caddy.yml   # Caddy mode"
if [ "$PROXY" = 1 ]; then
	PROXY_LINE="      - src/deploy/compose.proxy.yml"
fi
if [ "$CADDY" = 1 ]; then
	CADDY_LINE="      - src/deploy/compose.caddy.yml"
fi
if [ ! -f "$DIR/compose.yml" ]; then
	cat >"$DIR/compose.yml" <<EOF
# The Family Hub stack, written by install.sh. The services live in src/deploy/compose.yml, so an upgrade is a newer
# release tag checked out in src/ and \`docker compose up -d --build\` (src/docs/INSTALL.md, "Upgrades").
name: family-hub
include:
  - path:
      - src/deploy/compose.yml
$PROXY_LINE
$CADDY_LINE
    env_file: .env
EOF
	chmod 0644 "$DIR/compose.yml"
fi
docker compose --project-directory "$DIR" -f "$DIR/compose.yml" config --quiet || die "compose.yml does not validate"

HOST=${PUBLIC_URL#https://}
HOST=${HOST%%:*}
if [ "$UP" = 1 ]; then
	docker compose --project-directory "$DIR" -f "$DIR/compose.yml" up -d --build
fi
if [ "$NEXT" = 0 ]; then
	exit 0
fi

cat <<EOF

The stack is in $DIR. Next, from that folder:
EOF
if [ "$UP" = 0 ]; then
	echo "  0. docker compose up -d --build"
fi
if [ "$CADDY" = 1 ]; then
	echo "  1. Caddy gets the certificate of $HOST by itself once its DNS record points at this server and ports"
	echo "     80 and 443 are open (docker compose logs caddy)."
elif [ "$PROXY" = 1 ]; then
	echo "  1. Point your reverse proxy for $HOST at 127.0.0.1:$PORT (it must set X-Forwarded-For)."
else
	echo "  1. docker compose exec hub hub admin cloudflare connect --hostname $HOST"
	echo "     (open the link it prints, authorize, then: docker compose restart cloudflared)"
fi
cat <<EOF
  2. docker compose exec hub hub admin setup-link      → open it on your phone, make the first passkey
  3. Allow exact repos with the refs the deployer may run, never a wildcard (docs/INSTALL.md, "Which repos"):
       docker compose exec deployer deployer allow add 'github.com/<owner>/<repo>@<ref>,<ref>'
     (replace the placeholders with a repo you control; the entry is refused as it stands)
     and protect every listed ref on GitHub: only the owner may push to it.
  4. docker compose exec hub hub admin status
EOF
