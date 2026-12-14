#!/bin/sh
# Picks the Ollama models for this machine and prints them as .env lines.
#
#   scripts/pick-local-model.sh [options] > .env
#
#   --pull           also `ollama pull` the chosen models
#   --use-case NAME  canirun.ai category to choose from (default: chat)
#   --ram GB         system memory, instead of detecting it
#   --gpu NAME       GPU or Apple chip, e.g. "RTX 4070" or "Apple M3 Pro"
#   --vram GB        dedicated GPU memory
#   --no-gpu         rank for the CPU alone
#
# It detects the memory and GPU, asks canirun.ai's API
# (https://github.com/midudev/canirun.ai) to rank the chat models that fit,
# then keeps the best-ranked one with an Ollama tag that runs comfortably at
# Q4_K_M, the quantization `ollama pull` fetches by default. Only the memory
# size and the GPU's name go to canirun.ai. canirun.ai doesn't cover embedding
# models: the embedding model is nomic-embed-text, which runs anywhere.
#
# The .env lines go to stdout and everything else to stderr. Needs curl and
# jq. CANIRUN_URL points it at another instance of the API.
set -eu

CANIRUN_URL=${CANIRUN_URL:-https://canirun.ai}
MIN_TOKS=8       # slower than this, an answer takes minutes
LIGHT_BELOW=20   # tok/s; a slower main model gets a small LLM_MODEL_LIGHT
LIGHT_MAX_B=4    # largest LLM_MODEL_LIGHT, in billions of parameters
EMBEDDING_MODEL=nomic-embed-text
EMBEDDING_DIMENSIONS=768

say() { printf '%s\n' "$*" >&2; }
die() { say "pick-local-model: $*"; exit 1; }
usage() { awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2; exit "${1:-0}"; }
below() { awk -v a="$1" -v b="$2" 'BEGIN { exit !(a < b) }'; }

pull=0 use_case=chat ram= gpu= vram= no_gpu=0
while [ $# -gt 0 ]; do
	case $1 in
	--pull) pull=1 ;;
	--use-case) use_case=${2:?--use-case needs a value}; shift ;;
	--ram) ram=${2:?--ram needs a value}; shift ;;
	--gpu) gpu=${2:?--gpu needs a value}; shift ;;
	--vram) vram=${2:?--vram needs a value}; shift ;;
	--no-gpu) no_gpu=1 ;;
	-h | --help) usage ;;
	*) say "pick-local-model: unknown option $1"; usage 2 ;;
	esac
	shift
done

for tool in curl jq; do
	command -v "$tool" >/dev/null 2>&1 || die "needs $tool"
done
[ "$pull" = 0 ] || command -v ollama >/dev/null 2>&1 ||
	die "--pull needs ollama: https://ollama.com/download"

# ── Hardware ────────────────────────────────────────────────

gib() { awk -v n="$1" -v d="$2" 'BEGIN { printf "%.0f", n / d }'; }

case $(uname -s) in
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
esac
[ "$no_gpu" = 0 ] || { gpu= vram=; }
[ -n "$ram" ] || die "can't detect memory: pass --ram"

hardware=$(jq -nc --arg ram "$ram" --arg gpu "$gpu" --arg vram "$vram" '
	{ ramGb: ($ram | tonumber) }
	+ if $gpu == "" and $vram == "" then {}
	  else { gpu: ({}
		+ (if $gpu == "" then {} else { name: $gpu } end)
		+ (if $vram == "" then {} else { vramGb: ($vram | tonumber) } end)) }
	  end')

# ── canirun.ai ──────────────────────────────────────────────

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
# fit tightly come last, as a fallback.
cands=$(printf '%s' "$recs" | jq -r --argjson min "$MIN_TOKS" '
	.recommendations
	| map(select(.status == "comfortable" or .status == "tight")
		| select(([.quantization | scan("[0-9]+")][0] // "0" | tonumber) >= 4)
		| select(.estimatedTokensPerSecond == null or .estimatedTokensPerSecond >= $min))
	| sort_by(.status != "comfortable")
	| .[] | [.modelId, .status, .paramsBillions, (.estimatedTokensPerSecond // "-"), .name]
	| @tsv')

# The first with an Ollama tag is LLM_MODEL. When it is slow, the first small
# one after it is LLM_MODEL_LIGHT, for titles and summaries.
tab=$(printf '\t')
heavy= light=
while IFS=$tab read -r id status params toks name; do
	[ -n "$id" ] || continue
	[ "$toks" != - ] || toks=
	if [ -n "$heavy" ]; then
		[ "$status" = comfortable ] && ! below "$LIGHT_MAX_B" "$params" || continue
	fi
	tag=$(get "api/models/$(jq -rn --arg s "$id" '$s | @uri')" | jq -r '.ollamaId // empty') || continue
	[ -n "$tag" ] || continue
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
[ -n "$heavy" ] || die "no model with an Ollama tag fits this machine; a hosted API (see README) will do better"
say "EMBEDDING_MODEL $EMBEDDING_MODEL"

if [ "$pull" = 1 ]; then
	for tag in "$heavy" $light "$EMBEDDING_MODEL"; do
		ollama pull "$tag" >&2
	done
else
	say "Pull them with: ollama pull $heavy${light:+ && ollama pull $light} && ollama pull $EMBEDDING_MODEL"
fi

cat <<EOF
OPENAI_BASE_URL=http://host.docker.internal:11434/v1
LLM_MODEL=$heavy
${light:+LLM_MODEL_LIGHT=$light
}EMBEDDING_MODEL=$EMBEDDING_MODEL
EMBEDDING_DIMENSIONS=$EMBEDDING_DIMENSIONS
EOF
