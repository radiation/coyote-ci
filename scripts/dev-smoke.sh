#!/usr/bin/env bash
set -euo pipefail

build_timeout=${COYOTE_SMOKE_BUILD_TIMEOUT_SECONDS:-120}
[[ "$build_timeout" =~ ^[1-9][0-9]*$ ]] || { echo 'COYOTE_SMOKE_BUILD_TIMEOUT_SECONDS must be a positive integer' >&2; exit 1; }

for tool in docker curl jq git cmp mktemp; do
  command -v "$tool" >/dev/null || { echo "Missing required tool: $tool" >&2; exit 1; }
done

tmp=$(mktemp -d "${TMPDIR:-/tmp}/coyote-smoke-XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
slug=$(basename "$tmp" | tr '[:upper:]' '[:lower:]')
origin="/tmp/$slug.git"
phase=startup
trap 'echo "Development smoke failed during $phase (line $LINENO, project $slug). Inspect docker compose logs server worker frontend." >&2' ERR

api="http://$(docker compose port server 8080)/api"
web="http://$(docker compose port frontend 3000)/api"
curl -fsS "$api/health" >/dev/null
curl -fsS "$web/me" | jq -e '.. | strings | select(. == "disabled-mode-user")' >/dev/null
docker compose exec -T worker docker version --format 'Docker client {{.Client.Version}}, daemon {{.Server.Version}}'

phase='local Git checkout'
git init -q -b main "$tmp/src"
git -C "$tmp/src" -c user.name=Smoke -c user.email=smoke@localhost commit -q --allow-empty -m smoke
git -C "$tmp/src" bundle create "$tmp/origin.bundle" --all
for service in server worker; do
  docker compose exec -T "$service" test ! -e "$origin"
  docker compose cp "$tmp/origin.bundle" "$service:$origin.bundle"
  docker compose exec -T "$service" git clone -q --bare "$origin.bundle" "$origin"
  docker compose exec -T "$service" rm -- "$origin.bundle"
done

post() { curl -fsS -H 'Content-Type: application/json' --data-binary "$2" "$web/$1"; }
phase='project and saved job creation'
project=$(post projects "$(jq -n --arg slug "$slug" '{name:$slug,slug:$slug}')" | jq -er .data.id)
pipeline='version: 1
pipeline: {name: smoke, image: "alpine:3.20"}
steps:
  - name: verify
    run: test -f /.dockerenv && test -f /etc/alpine-release && echo coyote-pr1-ok | tee proof.txt
    artifacts: [{name: proof, path: proof.txt}]'
job=$(post jobs "$(jq -n --arg p "$project" --arg repo "file://$origin" --arg y "$pipeline" '{project_id:$p,name:"Smoke",repository_url:$repo,default_ref:"main",enabled:true,pipeline_yaml:$y}')" | jq -er .data.id)
build=$(curl -fsS -X POST "$web/jobs/$job/run" | jq -er .data.id)
echo "Project $slug; build $build"
phase='Docker build execution'
deadline=$((SECONDS + build_timeout))
while :; do
  state=$(curl -fsS "$web/builds/$build" | jq -er .data.status)
  case "$state" in
    success) break ;;
    failed|canceled) curl -fsS "$web/builds/$build/logs" >&2; break ;;
  esac
  (( SECONDS < deadline )) || break
  sleep 1
done
[[ "$state" == success ]] || { echo "Build $build ended or timed out in state: $state" >&2; exit 1; }

phase='persisted step log'
curl -fsS "$web/builds/$build/steps/0/logs" | jq -e 'any(.data.chunks[]; .chunk_text | contains("coyote-pr1-ok"))' >/dev/null
phase='artifact publication and download'
for ((attempt=0; attempt<30; attempt++)); do
  artifact=$(curl -fsS "$web/builds/$build/artifacts" | jq -r '.data.artifacts[] | select(.path=="proof.txt") | .id')
  [[ -n "$artifact" ]] && break
  sleep 1
done
[[ -n "$artifact" ]] || { echo "No proof.txt artifact for build $build" >&2; exit 1; }
curl -fsS "$web/builds/$build/artifacts/$artifact/download" -o "$tmp/download"
printf 'coyote-pr1-ok\n' | cmp - "$tmp/download"
echo "Verified persisted log and exact proof.txt bytes: build=$build artifact=$artifact"
