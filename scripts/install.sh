#!/bin/sh
# Installs Amberglow with Docker, or updates an install:
#
#   curl -fsSL https://raw.githubusercontent.com/Jumpst3r/amberglow/main/scripts/install.sh | sh
#
# It puts docker-compose.yml and .env in ~/amberglow, asks the first time which
# models to use, starts Amberglow, and prints its address and password. Run it
# again to update to the newest release: .env is kept.
#
# Options (after `sh -s --` when piped, e.g. `| sh -s -- --local`):
#   --dir DIR          install here instead of ~/amberglow
#   --version VERSION  a release such as v0.2.0 (default: the newest), or a
#                      branch, whose images are then built from source
#   --openai           use OpenAI, with the key in OPENAI_API_KEY or asked for
#   --local            use local models with Ollama, picked for this machine
#                      (scripts/pick-local-model.sh)
#   --port PORT        serve on this port (default 80, else the first free one
#                      from 8080)
#   --no-start         set up, but don't start
#
# Any other OpenAI-compatible API works too: set OPENAI_BASE_URL, LLM_MODEL
# and EMBEDDING_MODEL in .env (every setting is in .example.env) and run this
# again. Needs Docker with Compose 2.24 or newer, and curl. On Windows, run
# it in WSL.
set -eu

REPO=Jumpst3r/amberglow
RAW=https://raw.githubusercontent.com/$REPO
CODELOAD=https://codeload.github.com/$REPO/tar.gz

say() { printf '%s\n' "$*" >&2; }
die() { say "install: $*"; exit 1; }
usage() {
	if [ -f "$0" ] && head -n 2 "$0" | grep -q 'Installs Amberglow'; then
		awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2
	else
		say "Options: --dir DIR, --version VERSION, --openai, --local, --port PORT, --no-start"
		say "(see the top of $RAW/main/scripts/install.sh)"
	fi
	exit "${1:-0}"
}

dir=${AMBERGLOW_DIR:-${HOME:?}/amberglow} version='' provider='' port='' start=1
while [ $# -gt 0 ]; do
	case $1 in
	--dir) dir=${2:?--dir needs a directory}; shift ;;
	--version) version=${2:?--version needs a release or branch}; shift ;;
	--openai) provider=openai ;;
	--local) provider=local ;;
	--port) port=${2:?--port needs a number}; shift ;;
	--no-start) start=0 ;;
	-h | --help) usage ;;
	*) say "install: unknown option $1"; usage 2 ;;
	esac
	shift
done
case $port in *[!0-9]*) die "--port wants a number" ;; esac

# ── Questions ───────────────────────────────────────────────
# Piped into sh, stdin is this script: questions go to the terminal.

can_ask() { { true </dev/tty; } 2>/dev/null; }
ask() { # ask PROMPT: the answer on stdout
	printf '%s' "$1" >/dev/tty
	IFS= read -r answer </dev/tty || answer=''
	printf '%s' "$answer"
}
ask_secret() {
	stty -echo </dev/tty 2>/dev/null || true
	a=$(ask "$1")
	stty echo </dev/tty 2>/dev/null || true
	printf '\n' >/dev/tty
	printf '%s' "$a"
}

# ── .env ────────────────────────────────────────────────────
# get_env KEY prints KEY's value in .env; set_env KEY VALUE replaces any KEY=
# (or export KEY=) line with KEY=VALUE; del_env KEY drops them.

get_env() {
	[ -f .env ] || return 0
	sed -n "s/^[[:space:]]*\(export[[:space:]][[:space:]]*\)\{0,1\}$1=//p" .env | tail -n 1 |
		sed -e 's/[[:space:]]#.*$//' -e 's/[[:space:]]*$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}
del_env() {
	grep -v "^[[:space:]]*\(export[[:space:]][[:space:]]*\)\{0,1\}$1=" .env >.env.tmp || true
	cat .env.tmp >.env
	rm -f .env.tmp
}
set_env() {
	del_env "$1"
	printf '%s=%s\n' "$1" "$2" >>.env
}

# ── Docker ──────────────────────────────────────────────────

command -v curl >/dev/null 2>&1 || die "needs curl"
command -v docker >/dev/null 2>&1 ||
	die "needs Docker: install it from https://docs.docker.com/get-docker/ and run this again"
docker info >/dev/null 2>&1 ||
	die "Docker isn't running, or this user can't use it: start Docker (Docker Desktop, or 'sudo systemctl start docker'; on Linux, add yourself to the docker group), then run this again"
cv=$(docker compose version --short 2>/dev/null) ||
	die "needs Docker Compose v2 ('docker compose'): https://docs.docker.com/compose/install/"
cv=${cv#v}
major=${cv%%.*} minor=${cv#*.} minor=${minor%%.*}
case $major$minor in *[!0-9]*) die "can't read the Compose version '$cv'" ;; esac
[ "$major" -gt 2 ] || { [ "$major" -eq 2 ] && [ "$minor" -ge 24 ]; } ||
	die "needs Docker Compose 2.24 or newer (this is $cv): update Docker"

# ── What to install ─────────────────────────────────────────

if [ -z "$version" ]; then
	# The newest release, from where GitHub redirects /releases/latest.
	latest=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null) || latest=''
	case $latest in */releases/tag/*) version=${latest##*/releases/tag/} ;; esac
fi
if printf '%s\n' "$version" | grep -Eqx 'v?[0-9]+\.[0-9]+\.[0-9]+'; then
	version=v${version#v}
	ref=refs/tags/$version image_tag=${version#v} from_source=0
else
	# No release yet, or a branch: build the images from its source.
	[ -n "$version" ] || { say "No release yet: building from the main branch."; version=main; }
	ref=refs/heads/$version image_tag=local from_source=1
fi

mkdir -p "$dir"
cd "$dir"
dir=$(pwd)
[ ! -e .git ] || die "$dir is a git checkout: run 'docker compose up -d --build' there instead"
say "Installing Amberglow $version in $dir"

curl -fsSL "$RAW/$ref/docker-compose.yml" -o docker-compose.yml.tmp ||
	die "couldn't download docker-compose.yml for $version"
mv docker-compose.yml.tmp docker-compose.yml
[ -f .env ] || { : >.env; chmod 600 .env; }
set_env AMBERGLOW_VERSION "$image_tag"

# ── Models ──────────────────────────────────────────────────

ollama_up() { curl -fsS -m 3 http://127.0.0.1:11434/api/version >/dev/null 2>&1; }
base_url=$(get_env OPENAI_BASE_URL)
configured=$(get_env OPENAI_API_KEY)$base_url
if [ -z "$provider" ] && [ -z "$configured" ]; then
	if [ -n "${OPENAI_API_KEY:-}" ]; then
		provider=openai
	elif can_ask; then
		say ""
		say "Which models should answer your questions?"
		say "  1) OpenAI: needs an API key, and sends your papers' text to OpenAI"
		say "  2) Local, with Ollama on this machine: private, needs several GB"
		case $(ask "Choose 1 or 2: ") in
		1) provider=openai ;;
		2) provider=local ;;
		*) die "no models chosen: run this again" ;;
		esac
	elif ollama_up; then
		provider=local
	else
		die "choose the models: pass --openai (with OPENAI_API_KEY set) or --local, e.g. '| sh -s -- --local'"
	fi
fi

case $provider in
openai)
	key=${OPENAI_API_KEY:-}
	if [ -z "$key" ]; then
		can_ask || die "set OPENAI_API_KEY"
		key=$(ask_secret "OpenAI API key (https://platform.openai.com/api-keys): ")
	fi
	[ -n "$key" ] || die "no OpenAI API key"
	set_env OPENAI_API_KEY "$key"
	for k in OPENAI_BASE_URL LLM_MODEL LLM_MODEL_LIGHT LLM_CONTEXT_TOKENS EMBEDDING_MODEL EMBEDDING_DIMENSIONS; do
		del_env "$k"
	done
	if [ -n "$base_url" ]; then
		say "Switched the models to OpenAI's: a library indexed with other embeddings needs re-indexing."
	fi
	;;
local)
	if ! command -v ollama >/dev/null 2>&1; then
		if [ "$(uname -s)" = Linux ] && can_ask &&
			[ "$(ask "Ollama isn't installed. Install it with its official script (https://ollama.com/install.sh, uses sudo)? [y/N] ")" = y ]; then
			curl -fsSL https://ollama.com/install.sh | sh
		else
			die "install Ollama from https://ollama.com/download, start it, and run this again"
		fi
	fi
	n=0
	until ollama_up; do
		n=$((n + 1))
		[ "$n" -le 10 ] || die "Ollama isn't running: start the Ollama app (or 'ollama serve') and run this again"
		sleep 1
	done
	picker=$(mktemp)
	trap 'rm -f "$picker"' EXIT
	curl -fsSL "$RAW/$ref/scripts/pick-local-model.sh" -o "$picker" ||
		die "couldn't download pick-local-model.sh for $version"
	sh "$picker" --pull --write .env </dev/null
	;;
esac

# ── Port ────────────────────────────────────────────────────
# Port 80 gives the plain http://localhost, unless something else has it or
# Docker runs rootless (which can't publish it).

port_free() { # nothing answers on 127.0.0.1:PORT (curl: connection refused)
	rc=0
	curl -s -o /dev/null -m 2 "http://127.0.0.1:$1/" || rc=$?
	[ "$rc" -eq 7 ]
}
if [ -n "$port" ]; then
	set_env AMBERGLOW_PORT "$port"
elif [ -z "$(get_env AMBERGLOW_PORT)" ] && [ -z "$(docker compose ps -q frontend 2>/dev/null)" ]; then
	candidates="80 8080 8081 8082 8083 8084 8085"
	if docker info -f '{{.SecurityOptions}}' 2>/dev/null | grep -q rootless; then
		candidates=${candidates#80 }
	fi
	port=''
	for p in $candidates; do
		if port_free "$p"; then port=$p; break; fi
	done
	[ -n "$port" ] || die "ports 80 and 8080-8085 are taken: pass --port"
	[ "$port" = 80 ] || set_env AMBERGLOW_PORT "$port"
fi
port=$(get_env AMBERGLOW_PORT)

# ── Start ───────────────────────────────────────────────────

if [ "$from_source" = 1 ]; then
	say "Building the images from source: this takes several minutes."
	src=$(mktemp -d)
	trap 'rm -rf "$src"; rm -f "${picker:-}"' EXIT
	curl -fsSL "$CODELOAD/$ref" | tar -xz -C "$src" --strip-components=1 ||
		die "couldn't download the source of $version"
	AMBERGLOW_VERSION=$image_tag AMBERGLOW_REGISTRY=$(get_env AMBERGLOW_REGISTRY) \
		docker compose -f "$src/docker-compose.yml" --project-directory "$src" build
elif ! docker compose pull --policy missing; then
	die "couldn't download the images of $version (if they are private, 'docker login ghcr.io' first)"
fi

if [ "$start" = 0 ]; then
	say "Set up in $dir. Start it with: cd $dir && docker compose up -d"
	exit 0
fi

say "Starting Amberglow..."
if ! docker compose up -d --wait --wait-timeout 300; then
	docker compose ps -a >&2 || true
	docker compose logs --tail 20 >&2 || true
	die "Amberglow didn't start: see the logs above, or 'cd $dir && docker compose logs'"
fi

url=http://localhost
[ -z "$port" ] || [ "$port" = 80 ] || url=$url:$port
password=$(docker compose logs --no-log-prefix setup 2>/dev/null |
	sed -n 's/^Sign in at your Amberglow address with the password: //p' | tail -n 1)

say ""
say "Amberglow is running at $url"
if [ -n "$(get_env OIDC_ISSUER)" ]; then
	say "Sign in with your OpenID Connect provider."
elif [ -n "$(get_env AMBERGLOW_PASSWORD)$(get_env AMBERGLOW_PASSWORD_FILE)" ]; then
	say "Sign in with the password you set in $dir/.env."
elif [ -n "$password" ]; then
	say "Sign in with the password: $password"
fi
say ""
say "Settings: $dir/.env (every option is in .example.env in the repository)."
say "Update:   run this installer again.   Stop: cd $dir && docker compose down"
