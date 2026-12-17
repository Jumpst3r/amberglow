#!/bin/sh
# Picks the Ollama models for this machine and writes their settings.
#
#   scripts/pick-local-model.sh --pull --write .env
#
#   --write FILE     set the model settings in FILE (a .env) and keep the rest
#                    of it; without --write they are printed as .env lines
#   --pull           also `ollama pull` the chosen models, and give them the
#                    context window Amberglow needs (--context)
#   --context TOKENS the context window to run the chat models with (default
#                    32768; 0 leaves Ollama's own)
#   --use-case NAME  canirun.ai category to choose from (default: chat)
#   --ram GB         system memory, instead of detecting it
#   --gpu NAME       GPU or Apple chip, e.g. "RTX 4070" or "Apple M3 Pro"
#   --vram GB        dedicated GPU memory
#   --no-gpu         rank for the CPU alone
#   --no-detect      detect nothing: send canirun.ai only what --ram, --gpu
#                    and --vram say (asked for in a terminal when missing)
#   --model TAG      don't ask canirun.ai: use this Ollama model (e.g.
#                    qwen3:8b) to write the answers
#   --yes            send canirun.ai the hardware without asking first
#
# It asks canirun.ai's API (https://github.com/midudev/canirun.ai) to rank the
# chat models that fit this machine's memory and GPU, then keeps the
# best-ranked one with an Ollama tag that runs comfortably at Q4_K_M, the
# quantization `ollama pull` fetches by default. canirun.ai gets the memory
# size in GB, and the GPU's (or Apple chip's) name and memory size, if there
# is one: nothing else about the machine, its files or the library, though
# like any web request it sees the machine's IP address. The model details it
# then fetches name only canirun.ai's own models. Before it sends anything it
# shows exactly what it will send; in a terminal it first asks whether to
# detect the hardware, to type it in, or to name a model and not ask
# canirun.ai at all. canirun.ai doesn't cover embedding models: the
# embedding model is nomic-embed-text, which runs anywhere.
#
# Ollama runs a model with a small context window unless told otherwise (often
# 4096 tokens), and cuts a longer prompt short without an error. An answer's
# prompt holds many passages of your papers, so --pull also creates
# amberglow-<model>: the same model with the --context window (a Modelfile's
# num_ctx). The settings name that one, and LLM_CONTEXT_TOKENS tells the app
# the window's size.
#
# A FILE that already names an embedding model keeps it: changing it means
# re-indexing the library.
#
# Messages go to stderr. Needs curl, and jq or else Docker (it then runs jq's
# image). CANIRUN_URL points it at another instance of the API, OLLAMA_HOST at
# an Ollama that doesn't listen on 127.0.0.1:11434.
set -eu

# Everything runs from main, called on the script's last line, so a download
# cut short runs nothing.
main() {
# The .env it writes holds API keys and the password: keep what it makes
# private.
umask 077

CANIRUN_URL=${CANIRUN_URL:-https://canirun.ai}
MIN_TOKS=8       # slower than this, an answer takes minutes
LIGHT_BELOW=20   # tok/s; a slower main model gets a small LLM_MODEL_LIGHT
LIGHT_MAX_B=4    # largest LLM_MODEL_LIGHT, in billions of parameters
# Largest LLM_MODEL, in billions of parameters, when the models run on the CPU.
# canirun.ai's speed is how fast a model writes, but on a CPU reading the
# prompt takes longest: an answer's prompt holds about 12,000 tokens, which a
# 24B model reads at ~35 tokens/s on 8 cores, six of an answer's ten minutes.
CPU_MAX_B=${CPU_MAX_B:-8}
EMBEDDING_MODEL=nomic-embed-text
EMBEDDING_DIMENSIONS=768
JQ_IMAGE=ghcr.io/jqlang/jq:1.8.2@sha256:b9c68867e5766576263a222e91db3de422d802069c7af70440e667a95344e486

say() { printf '%s\n' "$*" >&2; }
die() { say "pick-local-model: $*"; exit 1; }
usage() { awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2; exit "${1:-0}"; }
below() { awk -v a="$1" -v b="$2" 'BEGIN { exit !(a < b) }'; }

pull=0 use_case=chat ram='' gpu='' vram='' no_gpu=0 write='' context=32768
detect=1 model='' yes=0 told=0
while [ $# -gt 0 ]; do
	case $1 in
	--pull) pull=1 ;;
	--write) write=${2:?--write needs a file}; shift ;;
	--context) context=${2:?--context needs a number}; shift ;;
	--use-case) use_case=${2:?--use-case needs a value}; shift ;;
	--ram) ram=${2:?--ram needs a value}; told=1; shift ;;
	--gpu) gpu=${2:?--gpu needs a value}; told=1; shift ;;
	--vram) vram=${2:?--vram needs a value}; told=1; shift ;;
	--no-gpu) no_gpu=1 told=1 ;;
	--no-detect) detect=0 told=1 ;;
	--model) model=${2:?--model needs an Ollama tag}; told=1; shift ;;
	--yes) yes=1 told=1 ;;
	-h | --help) usage ;;
	*) say "pick-local-model: unknown option $1"; usage 2 ;;
	esac
	shift
done

case $context in '' | *[!0-9]*) die "--context wants a number of tokens" ;; esac
command -v curl >/dev/null 2>&1 || die "needs curl"
if ! command -v jq >/dev/null 2>&1; then
	{ command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; } ||
		die "needs jq (https://jqlang.org/download/), or Docker to run it"
	say "jq isn't installed: running it with Docker, which is slower"
	# Stdin goes to the container only when jq reads it: with -n it would
	# take the caller's (a loop's input, or `curl | sh`'s script).
	jq() {
		for a; do
			case $a in
			--*) ;;
			-*n*) docker run --rm "$JQ_IMAGE" "$@" </dev/null; return ;;
			*) break ;;
			esac
		done
		docker run --rm -i "$JQ_IMAGE" "$@"
	}
fi
if [ "$pull" = 1 ]; then
	command -v ollama >/dev/null 2>&1 ||
		die "--pull needs Ollama: install it from https://ollama.com/download"
	ollama_url=${OLLAMA_HOST:-127.0.0.1:11434}
	case $ollama_url in http://* | https://*) ;; *) ollama_url=http://$ollama_url ;; esac
	curl -fsS -m 5 "$ollama_url/api/version" >/dev/null 2>&1 ||
		die "Ollama isn't running at $ollama_url: start the Ollama app (or 'ollama serve') and try again"
fi

# .env files. get_env FILE KEY prints KEY's value; set_env FILE KEY VALUE
# replaces any KEY= (or export KEY=) line with KEY=VALUE; del_env FILE KEY
# drops them.
get_env() {
	[ -f "$1" ] || return 0
	sed -n "s/^[[:space:]]*\(export[[:space:]][[:space:]]*\)\{0,1\}$2=//p" "$1" | tail -n 1 |
		sed -e 's/[[:space:]]#.*$//' -e 's/[[:space:]]*$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}
del_env() {
	[ -f "$1" ] || return 0
	grep -v "^[[:space:]]*\(export[[:space:]][[:space:]]*\)\{0,1\}$2=" "$1" >"$1.tmp" || true
	chmod 600 "$1.tmp"
	cat "$1.tmp" >"$1"
	chmod 600 "$1"
	rm -f "$1.tmp"
}
set_env() {
	# One line per setting: a value with a line break would add others.
	case $3 in *'
'* | *"$(printf '\r')"*) die "the value for $2 has a line break" ;; esac
	del_env "$1" "$2"
	printf '%s=%s\n' "$2" "$3" >>"$1"
	chmod 600 "$1"
}
# ollama_tag TAG: succeeds when TAG is a plain Ollama model tag (name, and
# optionally :variant), as a model's ollamaId from canirun.ai must be before
# it is pulled or written to .env.
ollama_tag() {
	case $1 in *'
'*) return 1 ;; esac
	printf '%s\n' "$1" | grep -Eqx '[a-z0-9._/-]+(:[A-Za-z0-9._-]+)?'
}

# ── Questions ───────────────────────────────────────────────
# Asked on the terminal, so they work when stdin is a pipe (the installer).

can_ask() { { true </dev/tty; } 2>/dev/null; }
ask() { # ask PROMPT: the answer on stdout
	printf '%s' "$1" >/dev/tty
	IFS= read -r answer </dev/tty || answer=''
	printf '%s' "$answer"
}
gb_or_empty() { # gb_or_empty VALUE NAME: VALUE, if it is a whole number of GB
	case $1 in *[!0-9]*) die "$2 wants a whole number of GB" ;; esac
	printf '%s' "$1"
}

if [ "$told" = 0 ] && can_ask; then
	say ""
	say "To pick a chat model that fits, this asks canirun.ai (https://canirun.ai)"
	say "which models run on this machine. It sends only the memory size in GB and"
	say "the GPU's name and memory size (and, as any web request, your IP address)."
	say "  1) Detect them here, and show what will be sent before sending it"
	say "  2) Type them in yourself"
	say "  3) Don't ask canirun.ai: name an Ollama model yourself"
	case $(ask "Choose 1, 2 or 3 [1]: ") in
	'' | 1) ;;
	2) detect=0 ;;
	3)
		model=$(ask "Ollama model to write the answers (e.g. qwen3:8b, see https://ollama.com/search): ")
		[ -n "$model" ] || die "no model named"
		;;
	*) die "choose 1, 2 or 3" ;;
	esac
fi

if [ -z "$model" ] && [ "$detect" = 0 ] && can_ask; then
	if [ -z "$ram" ]; then
		ram=$(gb_or_empty "$(ask "System memory (RAM), in GB: ")" "memory")
	fi
	if [ -z "$gpu$vram" ] && [ "$no_gpu" = 0 ]; then
		gpu=$(ask "GPU or Apple chip, e.g. \"RTX 4070\" or \"Apple M3 Pro\" (Enter for none): ")
		if [ -n "$gpu" ]; then
			case $gpu in Apple*) ;; *) vram=$(gb_or_empty "$(ask "Its memory (VRAM), in GB: ")" "VRAM") ;; esac
		fi
	fi
fi

heavy='' light=''
if [ -n "$model" ]; then
	heavy=$model
	say "LLM_MODEL       $heavy  (named, canirun.ai not asked)"
else
# Not indented: this else branch runs to the end of the canirun.ai section.

# ── Hardware ────────────────────────────────────────────────

gib() { awk -v n="$1" -v d="$2" 'BEGIN { printf "%.0f", n / d }'; }

# With --no-detect, only what was given or typed in.
if [ "$detect" = 1 ]; then case $(uname -s) in
Darwin)
	[ -n "$ram" ] || ram=$(gib "$(sysctl -n hw.memsize)" 1073741824)
	# Apple Silicon's GPU shares memory with the CPU; canirun.ai knows the
	# chips by name. Ollama doesn't use the GPU of an Intel Mac.
	if [ -z "$gpu$vram" ] && [ "$no_gpu" = 0 ]; then
		chip=$(sysctl -n machdep.cpu.brand_string 2>/dev/null || true)
		case $chip in Apple*) gpu=$chip ;; esac
	fi
	;;
Linux)
	[ -n "$ram" ] || ram=$(awk '/^MemTotal:/ { printf "%.0f", $2 / 1048576 }' /proc/meminfo)
	if [ -z "$gpu$vram" ] && [ "$no_gpu" = 0 ]; then
		# NVIDIA (also under WSL): the card with the most memory.
		if command -v nvidia-smi >/dev/null 2>&1; then
			line=$(nvidia-smi --query-gpu=memory.total,name --format=csv,noheader,nounits 2>/dev/null |
				sort -t, -k1,1nr | head -n 1) || line=
			if [ -n "$line" ]; then
				vram=$(gib "${line%%,*}" 1024)
				gpu=$(printf '%s' "${line#*,}" | sed 's/^ *//')
			fi
		fi
		# AMD: the amdgpu driver reports VRAM in sysfs. Skip integrated
		# graphics, whose few hundred MB are carved out of system memory.
		if [ -z "$vram" ]; then
			best=0
			for f in /sys/class/drm/card*/device/mem_info_vram_total; do
				[ -r "$f" ] || continue
				b=$(cat "$f")
				[ "$b" -gt "$best" ] || continue
				best=$b
				gpu=$(cat "${f%/*}/product_name" 2>/dev/null || true)
			done
			if [ "$best" -ge 2147483648 ]; then
				vram=$(gib "$best" 1073741824)
			else
				gpu=
			fi
		fi
	fi
	;;
*) [ -n "$ram" ] || die "can't detect memory on $(uname -s): pass --ram (and --gpu/--vram)" ;;
esac; fi
[ "$no_gpu" = 0 ] || { gpu='' vram=''; }
if [ "$detect" = 1 ]; then
	[ -n "$ram" ] || die "can't detect memory: pass --ram"
else
	[ -n "$ram" ] || die "--no-detect needs --ram (and --gpu, --vram if there is a GPU)"
fi

hardware=$(jq -nc --arg ram "$ram" --arg gpu "$gpu" --arg vram "$vram" '
	{ ramGb: ($ram | tonumber) }
	+ if $gpu == "" and $vram == "" then {}
	  else { gpu: ({}
		+ (if $gpu == "" then {} else { name: $gpu } end)
		+ (if $vram == "" then {} else { vramGb: ($vram | tonumber) } end)) }
	  end')

# ── canirun.ai ──────────────────────────────────────────────

say ""
say "This is what goes to $CANIRUN_URL/api/recommend:"
say "  memory: $ram GB${gpu:+, GPU: $gpu}${vram:+, GPU memory: $vram GB}"
say "  $(jq -nc --argjson hw "$hardware" --arg uc "$use_case" '{ hardware: $hw, useCase: $uc, limit: 25 }')"
if [ "$yes" = 0 ] && [ "$detect" = 1 ] && can_ask; then
	case $(ask "Send it? [Y/n] ") in
	[nN]*) die "nothing sent. Type the hardware in yourself (--no-detect), or name a model (--model TAG)" ;;
	esac
fi

# The API allows a few requests per address every 10 s: curl waits out a 429.
get() { curl -fsS -m 30 --retry 3 "$CANIRUN_URL/$1"; }
post() { curl -fsS -m 30 --retry 3 -H 'Content-Type: application/json' --data "$2" "$CANIRUN_URL/$1"; }

recs=$(post api/recommend "$(jq -nc --argjson hw "$hardware" --arg uc "$use_case" \
	'{ hardware: $hw, useCase: $uc, limit: 25 }')") ||
	die "canirun.ai's API didn't answer; try again, or see https://canirun.ai/"

say "canirun.ai sees: $(printf '%s' "$recs" | jq -r '.hardware |
	[ (.device // empty), (if .vramGb then "\(.vramGb) GB VRAM" else empty end),
	  (if .ramGb then "\(.ramGb) GB RAM" else empty end), "(\(.kind))" ] | join(", ")')"
kind=$(printf '%s' "$recs" | jq -r .hardware.kind)
[ "$(printf '%s' "$recs" | jq .count)" -gt 0 ] ||
	die "canirun.ai suggests no '$use_case' model here; try another --use-case, or see https://canirun.ai/"

# canirun.ai's ranking, best first, keeping the models it would run at 4 bits
# or more. Those also fit at Q4_K_M, the quantization `ollama pull` fetches,
# and run faster there: the speeds shown are lower bounds. Models that only
# fit tightly come last, as a fallback. On the CPU, none above CPU_MAX_B.
cpu_max=0
if [ "$kind" = cpu ]; then
	cpu_max=$CPU_MAX_B
	say "Models run on the CPU here: choosing among those of ${CPU_MAX_B}B parameters or fewer"
	say "(larger ones read an answer's prompt too slowly; CPU_MAX_B changes it)."
fi
cands=$(printf '%s' "$recs" | jq -r --argjson min "$MIN_TOKS" --argjson cpumax "$cpu_max" '
	.recommendations
	| map(select(.status == "comfortable" or .status == "tight")
		| select(([.quantization | scan("[0-9]+")][0] // "0" | tonumber) >= 4)
		| select(.estimatedTokensPerSecond == null or .estimatedTokensPerSecond >= $min)
		| select($cpumax == 0 or (.paramsBillions != null and .paramsBillions <= $cpumax)))
	| sort_by(.status != "comfortable")
	| .[] | [.modelId, .status, .paramsBillions, (.estimatedTokensPerSecond // "-"), .name]
	| @tsv')

# The first with an Ollama tag is LLM_MODEL. When it is slow, the first small
# one after it is LLM_MODEL_LIGHT, for titles and summaries.
tab=$(printf '\t')
while IFS=$tab read -r id status params toks name; do
	[ -n "$id" ] || continue
	[ "$toks" != - ] || toks=
	if [ -n "$heavy" ]; then
		if [ "$status" != comfortable ] || below "$LIGHT_MAX_B" "$params"; then continue; fi
	fi
	tag=$(get "api/models/$(jq -rn --arg s "$id" '$s | @uri')" | jq -r '.ollamaId // empty') || continue
	[ -n "$tag" ] || continue
	if ! ollama_tag "$tag"; then
		say "Skipping $id: canirun.ai gave it an Ollama tag that isn't one"
		continue
	fi
	speed=${toks:+, $toks+ tok/s}

	if [ -n "$heavy" ]; then
		light=$tag
		say "LLM_MODEL_LIGHT $tag  ($name$speed)"
		break
	fi
	heavy=$tag
	note=
	[ "$status" = comfortable ] || note="; tight: lower the context if Ollama runs out of memory"
	say "LLM_MODEL       $tag  ($name$speed$note)"
	if [ "$kind" = cpu ] || { [ -n "$toks" ] && below "$toks" "$LIGHT_BELOW"; }; then
		below "$LIGHT_MAX_B" "$params" || break
	else
		break
	fi
done <<EOF
$cands
EOF
if [ -z "$heavy" ]; then
	[ "$cpu_max" = 0 ] ||
		die "no model of ${cpu_max}B parameters or fewer with an Ollama tag fits this machine; name one with --model, or a hosted API (see README) will do better"
	die "no model with an Ollama tag fits this machine; a hosted API (see README) will do better"
fi
fi

# A library is indexed with its embedding model: keep the one FILE names.
embedding=$EMBEDDING_MODEL dims=$EMBEDDING_DIMENSIONS
if [ -n "$write" ] && [ -n "$(get_env "$write" EMBEDDING_MODEL)" ]; then
	embedding=$(get_env "$write" EMBEDDING_MODEL)
	dims=$(get_env "$write" EMBEDDING_DIMENSIONS)
	say "EMBEDDING_MODEL $embedding  (kept from $write: changing it means re-indexing)"
else
	say "EMBEDDING_MODEL $embedding"
fi

# with_context TAG: the name of TAG run with the --context window.
with_context() {
	if [ "$context" = 0 ]; then
		printf '%s' "$1"
	else
		printf 'amberglow-%s' "$1"
	fi
}
llm=$(with_context "$heavy")
llm_light=
[ -z "$light" ] || llm_light=$(with_context "$light")

if [ "$pull" = 1 ]; then
	for tag in "$heavy" $light "$embedding"; do
		ollama pull "$tag" >&2
	done
	if [ "$context" != 0 ]; then
		modelfile=$(mktemp)
		trap 'rm -f "$modelfile"' EXIT
		for tag in "$heavy" $light; do
			printf 'FROM %s\nPARAMETER num_ctx %s\n' "$tag" "$context" >"$modelfile"
			ollama create "$(with_context "$tag")" -f "$modelfile" >&2
		done
	fi
else
	say "Pull them with: ollama pull $heavy${light:+ && ollama pull $light} && ollama pull $embedding"
	if [ "$context" != 0 ]; then
		for tag in "$heavy" $light; do
			say "then give $tag a $context-token context window:"
			say "  printf 'FROM $tag\\nPARAMETER num_ctx $context\\n' > Modelfile && ollama create $(with_context "$tag") -f Modelfile"
		done
	fi
fi

if [ -n "$write" ]; then
	set_env "$write" OPENAI_BASE_URL http://host.docker.internal:11434/v1
	set_env "$write" LLM_MODEL "$llm"
	if [ -n "$llm_light" ]; then
		set_env "$write" LLM_MODEL_LIGHT "$llm_light"
	else
		del_env "$write" LLM_MODEL_LIGHT
	fi
	set_env "$write" EMBEDDING_MODEL "$embedding"
	if [ -n "$dims" ]; then
		set_env "$write" EMBEDDING_DIMENSIONS "$dims"
	fi
	if [ "$context" != 0 ]; then
		set_env "$write" LLM_CONTEXT_TOKENS "$context"
	fi
	say "Wrote the model settings to $write"
else
	printf '%s\n' "OPENAI_BASE_URL=http://host.docker.internal:11434/v1" "LLM_MODEL=$llm"
	[ -z "$llm_light" ] || printf '%s\n' "LLM_MODEL_LIGHT=$llm_light"
	printf '%s\n' "EMBEDDING_MODEL=$embedding" "EMBEDDING_DIMENSIONS=$dims"
	[ "$context" = 0 ] || printf '%s\n' "LLM_CONTEXT_TOKENS=$context"
fi
}

main "$@"
