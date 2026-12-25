#!/usr/bin/env bash
# moor.sh: the one client for the Mooring API on ns10 (see SKILL.md).
#
#   bash moor.sh GET    <path>                 read (pretty JSON on stdout)
#   bash moor.sh POST|PUT|PATCH <path> [body]  write; If-Match is filled in
#   bash moor.sh DELETE <path> [body]          (body: JSON text, @file or -)
#   bash moor.sh spec   <path-regex> [method]  route docs from openapi.json
#   bash moor.sh host   <name>                 reservation(s) by exact name
#   bash moor.sh etag   [path]                 ETag a write to path needs (default: the draft head)
#
# Writes that take effect at once on ns10 (deploy, restore, reconcile,
# adopt, import, leases snapshot, dhcpd restart, DNS sweep and finding
# removal, mooring and lifecycle settings unless ?dry_run=true) are refused
# unless --go is the first argument: pass it only after Dan's explicit go.
#
# Status line goes to stderr; exit 1 on HTTP >= 400, 2 on usage errors.
# Env: MOORING_URL, MOORING_AUTH (header file), MOORING_PIN_FILE.
set -euo pipefail

URL=${MOORING_URL:-https://ns10.apps.homelab.org:18443}
AUTH=${MOORING_AUTH:-$HOME/.mooring-auth}
PINFILE=${MOORING_PIN_FILE:-$HOME/.mooring-pin}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
SPEC=${MOORING_SPEC:-$HERE/../../../internal/api/openapi.json}

die() { echo "moor: $*" >&2; exit 2; }
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

GO=0
if [[ ${1:-} == --go ]]; then GO=1; shift; fi
[[ $# -ge 1 ]] || { sed -n '2,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' >&2; exit 2; }

curl_base() {
	[[ -r $AUTH ]] || die "no auth header file $AUTH (deploy/README.md §5)"
	[[ -r $PINFILE ]] || die "no pin file $PINFILE: one line sha256//<base64> (deploy/README.md §6)"
	local pin
	pin=$(<"$PINFILE")
	# -k only skips the CA chain check; the public-key pin is still enforced.
	# As written: gated() judges the path, so curl must not rewrite or expand it.
	CURL=(curl -sS -k --path-as-is --globoff --pinnedpubkey "$pin" -H @"$AUTH" --max-time 300)
}

# call METHOD PATH [BODYFILE] [extra curl args...]
call() {
	local method=$1 path=$2 bodyfile=${3:-}
	shift 3 || shift $#
	local out=$TMP/out hdr=$TMP/hdr status
	local args=(-X "$method" -o "$out" -D "$hdr" -w '%{http_code}')
	[[ -n $bodyfile ]] && args+=(-H 'Content-Type: application/json' --data-binary @"$bodyfile")
	status=$("${CURL[@]}" "${args[@]}" "$@" "$URL/api$path") || die "curl failed for $method $path"
	local etag loc
	etag=$(grep -i '^etag:' "$hdr" | tail -1 | cut -d' ' -f2- | tr -d '\r' || true)
	loc=$(grep -i '^location:' "$hdr" | tail -1 | cut -d' ' -f2- | tr -d '\r' || true)
	echo "moor: $method $path -> $status${etag:+ etag=$etag}${loc:+ location=$loc}" >&2
	if [[ -s $out ]]; then
		jq . "$out" 2>/dev/null || cat "$out"
	fi
	[[ $status -lt 400 ]]
}

etag() { # [PATH] the tag a write to PATH needs: a settings page has its own, all else the draft's
	local p=/v1/draft
	case "${1:-}" in /v1/settings/*) p=$1 ;; esac
	"${CURL[@]}" -o /dev/null -D - "$URL/api$p" | grep -i '^etag:' | cut -d' ' -f2- | tr -d '\r'
}

dry_run() { # QUERY -> 0 when the server reads a dry run: its first dry_run is true or 1
	local kv params=()
	IFS='&' read -ra params <<<"$1"
	for kv in ${params[@]+"${params[@]}"}; do
		# The server decodes names, so an encoded one may be an earlier dry_run.
		[[ ${kv%%=*} != *%* ]] || return 1
		case $kv in
		dry_run=true | dry_run=1) return 0 ;;
		dry_run | dry_run=*) return 1 ;;
		esac
	done
	return 1
}

gated() { # METHOD PATH -> 0 when the route needs Dan's go
	local m=$1 p=${2%%#*} q= # curl doesn't send a #fragment
	[[ $p != *\?* ]] || q=${p#*\?}
	p=${p%%\?*}
	# The server decodes %xx and this gate does not: ask for the go.
	[[ $p != *%* ]] || return 0
	case "$m $p" in
	"POST /v1/deployments" | "POST /v1/deployments/"*/restore | \
		"POST /v1/change-sets" | "POST /v1/operations/"*/resolve | \
		"POST /v1/reconcile" | "POST /v1/live/adopt" | \
		"POST /v1/import" | "POST /v1/import/live" | "PUT /v1/leases" | \
		"POST /v1/dhcpd/restart" | "POST /v1/deployments/cleanup" | \
		"POST /v1/dns/sweep" | "POST /v1/dns/findings/"*/remove | \
		"POST /v1/preserved/"*/restore | "DELETE /v1/preserved/"*) return 0 ;;
	"PATCH /v1/settings/mooring" | "PATCH /v1/settings/lifecycle") ! dry_run "$q" || return 1; return 0 ;;
	esac
	return 1
}

cmd=$1
shift
case "$cmd" in
spec)
	[[ $# -ge 1 ]] || die "spec <path-regex> [method]"
	[[ -r $SPEC ]] || die "no spec at $SPEC (set MOORING_SPEC)"
	jq --arg re "$1" --arg m "$(tr '[:upper:]' '[:lower:]' <<<"${2:-}")" '
	  . as $doc
	  | def deref: if type=="object" and has("$ref")
	      then ($doc.components.schemas[.["$ref"]|split("/")[-1]]) else . end;
	  .paths | to_entries[] | select(.key|test($re)) | .key as $p
	  | .value | to_entries[]
	  | select(.key|IN("get","post","put","patch","delete"))
	  | select($m=="" or .key==$m)
	  | {route: "\(.key|ascii_upcase) \($p)", summary: .value.summary,
	     description: .value.description,
	     params: [.value.parameters[]? | {name, in, required, description}],
	     body: (.value.requestBody.content["application/json"].schema? | deref),
	     responses: (.value.responses | with_entries(.value = .value.description))}
	' "$SPEC"
	;;
host)
	[[ $# -eq 1 ]] || die "host <name>"
	curl_base
	call GET "/v1/reservations?name=$(jq -rn --arg n "$1" '$n|@uri')"
	;;
etag)
	curl_base
	etag "${1:-}"
	;;
GET | get)
	[[ $# -eq 1 ]] || die "GET <path>"
	curl_base
	call GET "$1"
	;;
POST | PUT | PATCH | DELETE | post | put | patch | delete)
	method=$(tr '[:lower:]' '[:upper:]' <<<"$cmd")
	[[ $# -ge 1 && $# -le 2 ]] || die "$method <path> [json | @file | -]"
	path=$1
	if gated "$method" "$path" && [[ $GO -ne 1 ]]; then
		die "$method $path takes effect at once on ns10 (dhcpd, the store's history, DNS or settings): needs Dan's explicit go in this conversation, then --go"
	fi
	curl_base
	bodyfile=
	if [[ $# -eq 2 ]]; then
		bodyfile=$TMP/body
		case "$2" in
		-) cat >"$bodyfile" ;;
		@*) cp -- "${2#@}" "$bodyfile" ;;
		*) printf '%s' "$2" >"$bodyfile" ;;
		esac
		jq -e . "$bodyfile" >/dev/null 2>&1 || die "body is not valid JSON"
	fi
	tag=${MOOR_ETAG:-$(etag "$path")}
	[[ -n $tag ]] || die "could not read the ETag for $path"
	call "$method" "$path" "$bodyfile" -H "If-Match: $tag"
	;;
*) die "unknown command $cmd (GET POST PUT PATCH DELETE spec host etag)" ;;
esac
