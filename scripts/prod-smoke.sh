#!/usr/bin/env bash
set -euo pipefail
: "${WEB:?set WEB to the production ingress URL}" "${SMOKE_REPOSITORY:?set a Git repository reachable by server and worker}"
tmp=$(mktemp -d "${TMPDIR:-/tmp}/coyote-proof-XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
slug=$(basename "$tmp" | tr '[:upper:]' '[:lower:]')
api=${WEB%/}/api
request() {
  local args=()
  if [[ -n ${SMOKE_NETRC:-} ]]; then args+=(--netrc-file "$SMOKE_NETRC"); fi
  if [[ -n ${SMOKE_COOKIE_JAR:-} ]]; then args+=(--cookie "$SMOKE_COOKIE_JAR"); fi
  if [[ -n ${SMOKE_TOKEN_FILE:-} ]]; then args+=(-H "Authorization: Bearer $(cat "$SMOKE_TOKEN_FILE")"); fi
  curl -fsS --max-time 15 "${args[@]+"${args[@]}"}" "$@"
}
post() { request -H 'Content-Type: application/json' --data-binary "$2" "$api/$1"; }
trap 'echo "Production smoke failed at line $LINENO, project $slug, build ${build:-not-created}; inspect compose logs migrate server worker frontend" >&2' ERR
request "$api/readyz" >/dev/null
project=$(post projects "$(jq -n --arg name "$slug" '{name:$name,slug:$name}')" | jq -er .data.id)
pipeline='version: 1
pipeline: {name: proof, image: "alpine:3.20"}
steps:
  - name: verify
    run: test -f /.dockerenv && test -f /etc/alpine-release && test ! -e /var/run/docker.sock && echo coyote-compose-ok | tee proof.txt
    artifacts: [{name: proof, path: proof.txt}]'
job=$(post jobs "$(jq -n --arg project "$project" --arg repo "$SMOKE_REPOSITORY" --arg ref "${SMOKE_REF:-main}" --arg yaml "$pipeline" '{project_id:$project,name:"Proof",repository_url:$repo,default_ref:$ref,enabled:true,pipeline_yaml:$yaml}')" | jq -er .data.id)
build=$(request -X POST "$api/jobs/$job/run" | jq -er .data.id)
deadline=$((SECONDS + 240))
while :; do
  state=$(request "$api/builds/$build" | jq -er .data.status)
  [[ $state != success ]] || break
  if [[ $state == failed || $state == canceled || $SECONDS -ge $deadline ]]; then echo "build=$build status=$state" >&2; exit 1; fi
  sleep 1
done
request "$api/builds/$build/steps/0/logs" | jq -e 'any(.data.chunks[];.chunk_text|contains("coyote-compose-ok"))' >/dev/null
until artifact=$(request "$api/builds/$build/artifacts" | jq -er '.data.artifacts[]|select(.path=="proof.txt")|.id'); do
  (( SECONDS < deadline )) || { echo "Missing artifact for $build" >&2; exit 1; }; sleep 1
done
request "$api/builds/$build/artifacts/$artifact/download" -o "$tmp/download"
printf 'coyote-compose-ok\n' | cmp - "$tmp/download"
printf 'Verified persisted log and exact artifact: project=%s build=%s artifact=%s\n' "$slug" "$build" "$artifact"
