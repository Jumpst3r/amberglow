#!/bin/sh
# Installs Amberglow with Docker, or updates an install:
#
#   curl -fsSL https://github.com/Jumpst3r/amberglow/releases/latest/download/install.sh | sh
#
# That is this file as attached to the newest release, not the main branch.
# The release's SHA256SUMS lists it too, to check it before running it (see
# the README). It downloads the release's docker-compose.yml (and, for local
# models, pick-local-model.sh) from the release as well, and refuses them if
# they don't match that SHA256SUMS.
#
# It puts docker-compose.yml and .env in ~/amberglow, asks which models to use
# and the password to sign in with, starts Amberglow, checks that the models
# answer, and prints its address. Run it again to update to the newest
# release: .env is kept, and pressing Enter keeps each answer.
#
# Run from a clone of the repository (scripts/install.sh), it sets up that
# clone instead: the same questions, a .env beside its docker-compose.yml, and
# images built from its source. Run it again after a git pull to rebuild.
#
# Options (after `sh -s --` when piped, e.g. `| sh -s -- --local`):
#   --dir DIR          install here instead of ~/amberglow (or the clone)
#   --version VERSION  a release such as v0.2.0 (default: the newest), or a
#                      branch, whose images are then built from source
#   --openai           use OpenAI, with the key in OPENAI_API_KEY or asked for
#   --local            use local models with Ollama, picked for this machine
#                      (scripts/pick-local-model.sh)
#   --port PORT        serve on this port (default 80, else the first free one
#                      from 8080)
#   --dblp, --no-dblp  build (or don't) the offline index of dblp's metadata
#                      for computer-science papers: a 1.1 GB download, about
#                      ten minutes and 6 GB of disk (asked the first time)
#   --no-start         set up, but don't start
#
# Without a terminal to ask in, it needs --openai or --local, and generates
# the password. Any other OpenAI-compatible API (vLLM, LiteLLM, LM Studio, ...)
# is one of the choices it offers; every setting is in .example.env. Needs
# Docker with Compose 2.24 or newer, and curl. On Windows, run it in WSL.
set -eu

# Everything runs from main, called on the script's last line, so a download
# cut short (`curl | sh`) runs nothing.
main() {
# .env holds the API key and the password: files this script makes are the
# user's alone.
umask 077

REPO=Jumpst3r/amberglow
RAW=https://raw.githubusercontent.com/$REPO
RELEASES=https://github.com/$REPO/releases
CODELOAD=https://codeload.github.com/$REPO/tar.gz
OPENAI_URL=https://api.openai.com/v1
OLLAMA_URL=http://host.docker.internal:11434/v1

say() { printf '%s\n' "$*" >&2; }
die() { say "install: $*"; exit 1; }
# This script's own file, when it is run as one (not piped into sh).
own_file() { [ -f "$0" ] && head -n 2 "$0" | grep -q 'Installs Amberglow'; }
usage() {
	if own_file; then
		awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2
	else
		say "Options: --dir DIR, --version VERSION, --openai, --local, --port PORT, --dblp, --no-dblp, --no-start"
		say "(see the top of $RELEASES/latest/download/install.sh)"
	fi
	exit "${1:-0}"
}
is_clone() { [ -e "$1/.git" ] && [ -f "$1/docker-compose.yml" ] && [ -f "$1/scripts/install.sh" ]; }
sha256() { # sha256 FILE: its SHA-256, in hex
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	else
		return 1
	fi
}

dir=${AMBERGLOW_DIR:-} version='' provider='' port='' start=1 dblp=''
while [ $# -gt 0 ]; do
	case $1 in
	--dir) dir=${2:?--dir needs a directory}; shift ;;
	--version) version=${2:?--version needs a release or branch}; shift ;;
	--openai) provider=openai ;;
	--local) provider=local ;;
	--port) port=${2:?--port needs a number}; shift ;;
	--dblp) dblp=on ;;
	--no-dblp) dblp=off ;;
	--no-start) start=0 ;;
	-h | --help) usage ;;
	*) say "install: unknown option $1"; usage 2 ;;
	esac
	shift
done
case $port in *[!0-9]*) die "--port wants a number" ;; esac

# Run as scripts/install.sh in a clone, the clone is the install.
if [ -z "$dir" ] && own_file; then
	here=$(cd "$(dirname "$0")/.." && pwd)
	! is_clone "$here" || dir=$here
fi
dir=${dir:-${HOME:?}/amberglow}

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
ask_until() { # ask_until PROMPT: asks again while the answer is empty
	tries=0
	while [ "$tries" -lt 3 ]; do
		a=$(ask "$1")
		if [ -n "$a" ]; then
			printf '%s' "$a"
			return 0
		fi
		tries=$((tries + 1))
	done
	return 1
}
yes_no() { # yes_no PROMPT DEFAULT(y|n): succeeds on yes
	case $(ask "$1") in
	[yY]*) return 0 ;;
	[nN]*) return 1 ;;
	*) [ "$2" = y ] ;;
	esac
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
	chmod 600 .env.tmp
	cat .env.tmp >.env
	chmod 600 .env
	rm -f .env.tmp
}
set_env() {
	# One line per setting: a value with a line break would add others.
	case $2 in *'
'* | *"$(printf '\r')"*) die "the value for $1 has a line break" ;; esac
	del_env "$1"
	printf '%s=%s\n' "$1" "$2" >>.env
	chmod 600 .env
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

# fetch PATH DEST: PATH (a file of the repository) as of $version, into DEST.
# From the release's assets when it has a SHA256SUMS, refusing a file that
# doesn't match it; otherwise from the tag or branch ($ref).
fetch() {
	if [ -z "$sums" ]; then
		curl -fsSL "$RAW/$ref/$1" -o "$2"
		return
	fi
	name=${1##*/}
	want=$(printf '%s\n' "$sums" | awk -v n="$name" '$2 == n || $2 == "*" n { print $1; exit }')
	[ -n "$want" ] || die "$name isn't in the SHA256SUMS of $version"
	curl -fsSL "$RELEASES/download/$version/$name" -o "$2" || return 1
	got=$(sha256 "$2") || die "needs sha256sum or shasum to check what it downloads"
	if [ "$got" != "$want" ]; then
		rm -f "$2"
		die "$name of $version doesn't match the release's SHA256SUMS: not using it"
	fi
}
sums=''

clone=0
if is_clone "$dir"; then
	clone=1
	[ -z "$version" ] || die "$dir is a clone: check out the version you want with git instead of --version"
	cd "$dir"
	dir=$(pwd)
	say "Setting up the clone in $dir (images built from its source)"
	[ -f .env ] || { : >.env; chmod 600 .env; }
	# Not a release's tag, so a plain 'docker compose up' builds this source
	# rather than pulling published images.
	set_env AMBERGLOW_VERSION local
else
	[ ! -e "$dir/.git" ] || die "$dir is a git checkout of something else: pass --dir"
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
	say "Installing Amberglow $version in $dir"

	# A release's files come from the release itself, checked against its
	# SHA256SUMS. Releases published before those were attached (v0.2.0 and
	# older) have none: their files come from the release's git tag, as the
	# installer always fetched them.
	sums=''
	if [ "$from_source" = 0 ]; then
		sums=$(curl -fsSL "$RELEASES/download/$version/SHA256SUMS" 2>/dev/null) || sums=''
		[ -n "$sums" ] || say "Release $version has no SHA256SUMS: using the files of its git tag, unchecked."
	fi

	fetch docker-compose.yml docker-compose.yml.tmp ||
		die "couldn't download docker-compose.yml for $version"
	mv docker-compose.yml.tmp docker-compose.yml
	[ -f .env ] || { : >.env; chmod 600 .env; }
	set_env AMBERGLOW_VERSION "$image_tag"
fi
# An .env from before this script made it private.
chmod 600 .env

# Has this install started before? Then its library may be indexed already,
# and the setup service has made (and printed) a password.
started_before=0
[ -z "$(docker compose ps -a -q setup 2>/dev/null)" ] || started_before=1

# ── Models ──────────────────────────────────────────────────

ollama_up() { curl -fsS -m 3 http://127.0.0.1:11434/api/version >/dev/null 2>&1; }
base_url=$(get_env OPENAI_BASE_URL)
case ${base_url:-$OPENAI_URL} in
"$OPENAI_URL") was=openai ;;
"$OLLAMA_URL") was=local ;;
*) was=other ;;
esac
# A .env copied from .example.env names OpenAI's URL but no key: not set up.
configured=0
if [ -n "$(get_env OPENAI_API_KEY)" ] || [ "$was" != openai ]; then
	configured=1
fi

if [ -z "$provider" ] && [ "$configured" = 1 ] && can_ask; then
	llm=$(get_env LLM_MODEL) emb=$(get_env EMBEDDING_MODEL)
	say ""
	say "Models in .env: ${llm:-gpt-4.1} answers, ${emb:-text-embedding-3-large} indexes your papers"
	say "  (at ${base_url:-$OPENAI_URL})"
	yes_no "Keep them? [Y/n] " y || configured=0
fi

if [ -z "$provider" ] && [ "$configured" = 0 ]; then
	if can_ask; then
		say ""
		say "Which models should answer your questions?"
		say "  1) OpenAI: needs an API key, and sends your papers' text to OpenAI"
		say "  2) Local, with Ollama on this machine: private, needs several GB"
		say "  3) Another OpenAI-compatible API (vLLM, LiteLLM, LM Studio, a hosted one)"
		tries=0
		while [ -z "$provider" ]; do
			case $(ask "Choose 1, 2 or 3: ") in
			1) provider=openai ;;
			2) provider=local ;;
			3) provider=other ;;
			*)
				tries=$((tries + 1))
				[ "$tries" -lt 3 ] || die "no models chosen: run this again"
				;;
			esac
		done
	elif [ -n "${OPENAI_API_KEY:-}" ]; then
		provider=openai
	elif ollama_up; then
		provider=local
	else
		die "choose the models: pass --openai (with OPENAI_API_KEY set) or --local, e.g. '| sh -s -- --local'"
	fi
fi

# A library is indexed with one embedding model. Moving to another kind of
# API drops the embedding settings, so the new API's own model is used.
embedding_in_use() { # EMBEDDING_MODEL, or the default docker-compose.yml gives it
	e=$(get_env EMBEDDING_MODEL)
	printf '%s' "${e:-text-embedding-3-large}"
}
old_embedding=$(embedding_in_use)
if [ -n "$provider" ] && { [ "$provider" != "$was" ] || [ "$provider" = other ]; }; then
	for k in EMBEDDING_MODEL EMBEDDING_DIMENSIONS EMBEDDING_BASE_URL EMBEDDING_API_KEY; do
		del_env "$k"
	done
fi

case $provider in
openai)
	key=${OPENAI_API_KEY:-}
	if [ -n "$key" ]; then
		say "Using the OpenAI API key in OPENAI_API_KEY."
	else
		can_ask || die "set OPENAI_API_KEY"
		key=$(ask_secret "OpenAI API key (https://platform.openai.com/api-keys): ")
	fi
	[ -n "$key" ] || die "no OpenAI API key"
	set_env OPENAI_API_KEY "$key"
	for k in OPENAI_BASE_URL LLM_MODEL LLM_MODEL_LIGHT LLM_CONTEXT_TOKENS; do
		del_env "$k"
	done
	say "Models: gpt-4.1 answers, $(embedding_in_use) indexes your papers."
	;;
local)
	if ! command -v ollama >/dev/null 2>&1; then
		if [ "$(uname -s)" = Linux ] && can_ask &&
			yes_no "Ollama isn't installed. Install it with its official script (https://ollama.com/install.sh, uses sudo)? [y/N] " n; then
			# What it installs is for every user of the machine.
			(umask 022 && curl -fsSL https://ollama.com/install.sh | sh)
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
	if [ "$clone" = 1 ]; then
		picker=$dir/scripts/pick-local-model.sh
	else
		picker=$(mktemp)
		trap 'rm -f "$picker"' EXIT
		fetch scripts/pick-local-model.sh "$picker" ||
			die "couldn't download pick-local-model.sh for $version"
	fi
	sh "$picker" --pull --write .env </dev/null
	;;
other)
	say ""
	say "The API's base URL, usually ending in /v1. A server on this machine can be"
	say "given as localhost: Amberglow reaches it as host.docker.internal."
	url=$(ask_until "Base URL (e.g. http://localhost:8000/v1): ") || die "no base URL"
	url=$(printf '%s' "$url" | sed -E -e 's#/+$##' \
		-e 's#^(https?://)(localhost|127\.0\.0\.1|\[::1\])([:/]|$)#\1host.docker.internal\3#')
	case $url in http://* | https://*) ;; *) die "the base URL must start with http:// or https://" ;; esac
	key=$(ask_secret "API key (Enter if it needs none): ")
	llm=$(ask_until "Chat model, which writes the answers: ") || die "no chat model"
	emb=$(ask_until "Embedding model, which indexes your papers: ") || die "no embedding model"
	ctx=$(ask "The chat model's context window in tokens (Enter if unknown): ")
	case $ctx in *[!0-9]*) die "the context window wants a number of tokens" ;; esac
	set_env OPENAI_BASE_URL "$url"
	if [ -n "$key" ]; then set_env OPENAI_API_KEY "$key"; else del_env OPENAI_API_KEY; fi
	set_env LLM_MODEL "$llm"
	del_env LLM_MODEL_LIGHT
	set_env EMBEDDING_MODEL "$emb"
	if [ -n "$ctx" ]; then set_env LLM_CONTEXT_TOKENS "$ctx"; else del_env LLM_CONTEXT_TOKENS; fi
	;;
esac

if [ "$started_before" = 1 ] && [ "$(embedding_in_use)" != "$old_embedding" ]; then
	say "The embedding model changed ($old_embedding to $(embedding_in_use)):"
	say "papers already in the library need re-indexing."
fi

# ── Sign-in ─────────────────────────────────────────────────
# Asked on the first setup only; left empty, the setup service generates one.
# Single-quoted in .env, so Compose takes it literally ($, # and spaces too).

if [ -z "$(get_env OIDC_ISSUER)$(get_env AMBERGLOW_PASSWORD)$(get_env AMBERGLOW_PASSWORD_FILE)" ] &&
	[ "$started_before" = 0 ] && can_ask; then
	say ""
	say "The password you'll sign in with."
	tries=0
	while :; do
		tries=$((tries + 1))
		[ "$tries" -le 3 ] || die "no password set: run this again"
		pw=$(ask_secret "Password (at least 8 characters; Enter to generate one): ")
		[ -n "$pw" ] || break
		if [ "${#pw}" -lt 8 ]; then
			say "That's shorter than 8 characters."
			continue
		fi
		case $pw in *"'"*) say "It can't contain a single quote (')."; continue ;; esac
		if [ "$(ask_secret "Again: ")" != "$pw" ]; then
			say "Those don't match."
			continue
		fi
		set_env AMBERGLOW_PASSWORD "'$pw'"
		break
	done
fi

# ── DBLP ────────────────────────────────────────────────────
# Optional: an offline copy of dblp's metadata, from which computer-science
# papers get their authors, venue and BibTeX (without it, they don't). The
# dblp-index service (profile dblp) builds it; AMBERGLOW_DBLP keeps the
# answer, so updates rebuild it from a newer dump. Asked once: --dblp and
# --no-dblp change it.

[ -n "$dblp" ] || dblp=$(get_env AMBERGLOW_DBLP)
if [ -n "$(get_env DBLP_INDEX_HOST_DIR)" ]; then
	dblp=off # an index of the operator's own, built outside this installer
elif [ -z "$dblp" ] && can_ask; then
	say ""
	say "Offline metadata from dblp (optional): computer-science papers then get"
	say "their authors, venue and BibTeX from a local copy of dblp.org. It is a"
	say "1.1 GB download, built in the background in about ten minutes; it takes"
	say "about 6 GB of disk."
	if yes_no "Download it? [y/N] " n; then dblp=on; else dblp=off; fi
fi
case $dblp in
on | off) set_env AMBERGLOW_DBLP "$dblp" ;;
'') ;;
*) say "AMBERGLOW_DBLP is '$dblp' in .env: taking it as off"; dblp=off ;;
esac
# The dblp-index service's image, built or pulled with the others.
with_dblp=''
[ "$dblp" != on ] || with_dblp=1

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
say ""
say "Wrote the settings to $dir/.env"

# ── Rootless Docker ─────────────────────────────────────────
# Rootless Docker keeps the containers' bridge in rootlesskit's own network
# namespace, so host.docker.internal (that bridge's address) is not this
# machine and host-relay can't reach it: a model server on 127.0.0.1 is out
# of reach. rootlesskit's gateway, 10.0.2.2, leads to this machine's loopback
# once Docker allows it (DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=
# false) and host-gateway names it (host-gateway-ip in daemon.json). Asked,
# as it changes Docker's settings and restarts it.

names_host() { # a model URL in .env names host.docker.internal
	for k in OPENAI_BASE_URL EMBEDDING_BASE_URL RERANK_URL; do
		case $(get_env "$k") in *://host.docker.internal | *://host.docker.internal[:/]*) return 0 ;; esac
	done
	return 1
}
rootlesskit_args() { # the arguments rootlesskit runs with, for this user's Docker
	ps -o args= -u "$(id -u)" 2>/dev/null | grep -m 1 -E '^[^ ]*rootlesskit ' || true
}
config_home=${XDG_CONFIG_HOME:-$HOME/.config}
daemon_json=$config_home/docker/daemon.json
dropin=$config_home/systemd/user/docker.service.d/amberglow-host-loopback.conf
loopback_off() { case " $(rootlesskit_args) " in *" --disable-host-loopback "*) return 0 ;; esac; return 1; }
gateway_set() { grep -q '"host-gateway-ips\{0,1\}"[^]}]*10\.0\.2\.2' "$daemon_json" 2>/dev/null; }

# set_gateway adds host-gateway-ip to daemon.json, keeping what is there,
# and fails without a change if Docker would refuse the result.
set_gateway() {
	mkdir -p "$(dirname "$daemon_json")"
	if [ ! -s "$daemon_json" ] || [ -z "$(tr -d ' \t\r\n{}' <"$daemon_json")" ]; then
		printf '{\n  "host-gateway-ip": "10.0.2.2"\n}\n' >"$daemon_json"
		return 0
	fi
	if grep -q '"host-gateway-ip' "$daemon_json"; then
		say "$daemon_json already sets host-gateway-ip: change it to 10.0.2.2 yourself."
		return 1
	fi
	cp "$daemon_json" "$daemon_json.before-amberglow"
	sed '0,/{/s//{\n  "host-gateway-ip": "10.0.2.2",/' "$daemon_json.before-amberglow" >"$daemon_json"
	if command -v dockerd >/dev/null 2>&1 && ! dockerd --validate --config-file "$daemon_json" >/dev/null 2>&1; then
		cp "$daemon_json.before-amberglow" "$daemon_json"
		say "Couldn't add host-gateway-ip to $daemon_json: add it yourself."
		return 1
	fi
	say "Added host-gateway-ip to $daemon_json (the old one is $daemon_json.before-amberglow)."
}

rootless_todo=''
if docker info -f '{{.SecurityOptions}}' 2>/dev/null | grep -q rootless && names_host; then
	args=$(rootlesskit_args)
	if [ -z "$args" ]; then
		say ""
		say "Docker runs rootless, but rootlesskit isn't running as $(id -un): if the models"
		say "don't answer, see \"Rootless Docker\" in the README."
	elif loopback_off || ! gateway_set; then
		rootless_todo=1
		net=$(printf '%s\n' "$args" | sed -n 's/.*--net=\([^ ]*\).*/\1/p')
		say ""
		say "Docker runs rootless here, so the containers can't reach a model server on"
		say "this machine's 127.0.0.1 (where Ollama listens). Two changes to Docker fix it:"
		say "  1. let it reach this machine's loopback, in $dropin:"
		say "       [Service]"
		say "       Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=false"
		say "  2. make host.docker.internal lead there, in $daemon_json:"
		say "       \"host-gateway-ip\": \"10.0.2.2\""
		say "  then restart it: systemctl --user daemon-reload && systemctl --user restart docker"
		say "Every container of this Docker can then reach services on this machine's"
		say "127.0.0.1, not only Ollama."
		if [ "$net" != slirp4netns ]; then
			say "(10.0.2.2 is slirp4netns's address for it; Docker uses ${net:-another network}"
			say "here, where it may differ.)"
		elif can_ask && systemctl --user cat docker.service >/dev/null 2>&1 &&
			yes_no "Make these changes and restart Docker now (its running containers restart too)? [y/N] " n; then
			if loopback_off; then
				mkdir -p "$(dirname "$dropin")"
				printf '[Service]\nEnvironment=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=false\n' >"$dropin"
			fi
			if gateway_set || set_gateway; then
				say "Restarting Docker..."
				systemctl --user daemon-reload && systemctl --user restart docker ||
					die "Docker didn't restart: see 'systemctl --user status docker'"
				n=0
				until docker info >/dev/null 2>&1; do
					n=$((n + 1))
					[ "$n" -le 30 ] || die "Docker didn't come back: see 'systemctl --user status docker'"
					sleep 1
				done
				if loopback_off; then
					say "Docker still blocks this machine's loopback: see 'systemctl --user cat docker'."
				else
					rootless_todo=''
					say "Done: the containers reach this machine's 127.0.0.1 as host.docker.internal."
				fi
			fi
		fi
	fi
fi

# ── Start ───────────────────────────────────────────────────

if [ "$clone" = 1 ]; then
	say "Building the images from this clone: the first time takes several minutes."
	docker compose ${with_dblp:+--profile dblp} build || die "the build failed: see above"
elif [ "$from_source" = 1 ]; then
	say "Building the images from source: this takes several minutes."
	src=$(mktemp -d)
	trap 'rm -rf "$src"; rm -f "${picker:-}"' EXIT
	# The images copy these files as they are: readable by the containers'
	# own users, not only this one.
	(umask 022 && curl -fsSL "$CODELOAD/$ref" | tar -xz -C "$src" --strip-components=1) ||
		die "couldn't download the source of $version"
	AMBERGLOW_VERSION=$image_tag AMBERGLOW_REGISTRY=$(get_env AMBERGLOW_REGISTRY) \
		docker compose -f "$src/docker-compose.yml" --project-directory "$src" ${with_dblp:+--profile dblp} build
elif ! docker compose ${with_dblp:+--profile dblp} pull --policy missing; then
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
# Not part of the --wait above: it runs for minutes, or exits at once when
# the dump hasn't changed since the last build.
if [ -n "$with_dblp" ]; then
	docker compose --profile dblp up -d dblp-index ||
		say "The dblp index didn't start: see 'cd $dir && docker compose --profile dblp logs dblp-index'"
fi

# ── Model check ─────────────────────────────────────────────
# The API asks the models for an answer and an embedding when it starts, and
# logs what it finds (package modelcheck). A model server loading a model can
# take a while: wait up to two minutes for it.

model_check() { # the backend's model check lines since it started, from its JSON log
	docker compose logs --no-log-prefix --since "$1" backend 2>/dev/null |
		sed -n -E 's/.*"msg":"(model check([^"\\]|\\.)*)".*/\1/p' | sed 's/\\"/"/g'
}
checked=''
id=$(docker compose ps -q backend 2>/dev/null) || id=''
since=''
[ -z "$id" ] || since=$(docker inspect -f '{{.State.StartedAt}}' "$id" 2>/dev/null) || since=''
if [ -n "$since" ]; then
	say "Checking that the models answer..."
	n=0
	while [ "$n" -lt 60 ]; do
		checked=$(model_check "$since")
		case $checked in *"models answer"* | *"works now"* | *"checking again every"*) break ;; esac
		sleep 2
		n=$((n + 1))
	done
fi

url=http://localhost
[ -z "$port" ] || [ "$port" = 80 ] || url=$url:$port
password=$(docker compose logs --no-log-prefix setup 2>/dev/null |
	sed -n 's/^Sign in at your Amberglow address with the password: //p' | tail -n 1)

say ""
case $(printf '%s\n' "$checked" | tail -n 1) in
*"models answer"* | *"works now"*)
	say "The models answer." ;;
*"checking again every"*)
	say "The models don't answer yet:"
	printf '%s\n' "$checked" | grep -v 'checking again every' | sed 's/^model check (\([^)]*\)): /  \1: /' >&2
	if [ -n "$rootless_todo" ]; then
		say "Docker runs rootless and can't reach this machine's 127.0.0.1 yet: make the"
		say "two changes to Docker shown above, restart it, and run this again."
	else
		say "Fix the model settings in $dir/.env and run this again."
	fi
	say "Amberglow keeps checking every minute, and shows admins the problem in the app." ;;
*)
	say "The model check hasn't finished: see it with"
	say "  cd $dir && docker compose logs backend | grep 'model check'" ;;
esac

say ""
say "Amberglow is running at $url"
if [ -n "$(get_env OIDC_ISSUER)" ]; then
	say "Sign in with your OpenID Connect provider."
elif [ -n "$(get_env AMBERGLOW_PASSWORD)$(get_env AMBERGLOW_PASSWORD_FILE)" ]; then
	say "Sign in with the password you set (it is in $dir/.env)."
elif [ -n "$password" ]; then
	say "Sign in with the password: $password"
fi
if [ -n "$with_dblp" ]; then
	say "dblp's metadata is downloading and being indexed in the background (about"
	say "ten minutes); papers are enriched from it once it's done. Follow it with:"
	say "  cd $dir && docker compose --profile dblp logs -f dblp-index"
fi
say ""
say "Settings: $dir/.env (every option is in .example.env in the repository)."
if [ "$clone" = 1 ]; then
	say "Update:   git pull, then run scripts/install.sh again.   Stop: docker compose down"
else
	say "Update:   run this installer again.   Stop: cd $dir && docker compose down"
fi
}

main "$@"
