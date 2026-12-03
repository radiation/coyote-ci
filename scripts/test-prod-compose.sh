#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export SITE_DIR=/tmp/coyote-structural WORKSPACE_ROOT=/tmp/coyote-structural/workspaces TRUSTED_PROXY_NETWORK=coyote-private-proxy
export MIGRATION_SCHEMA_TARGET=62
digest=$(printf '%064d' 1)
for component in SERVER FRONTEND WORKER MIGRATE MCP; do export "COYOTE_${component}_IMAGE=example.org/$component@sha256:$digest"; done
for database in external bundled; do
  for auth in oidc header evaluation; do
    for profile in off on; do
      args=(-p coyote-structural -f docker-compose.prod.yml)
      [[ $database != bundled ]] || args+=(-f deploy/compose/postgres.yml)
      [[ $auth == oidc ]] || args+=(-f "deploy/compose/$auth.yml")
      [[ $profile == off ]] || args+=(--profile mcp)
      docker compose "${args[@]}" config --format json | jq -e --arg db "$database" --arg auth "$auth" --arg profile "$profile" '
        .services as $s | .name=="coyote-structural" and
        (($s|has("db"))==($db=="bundled")) and (($s|has("mcp"))==($profile=="on")) and
        (if $db=="bundled" then $s.migrate.depends_on.db.condition=="service_healthy" else true end) and
        all($s[]; .build==null and .container_name==null) and
        all($s|to_entries[]|select(.key!="frontend"); (.value.ports//[]|length)==0) and
        (if $auth=="header" then ($s.frontend.ports//[]|length)==0 else ($s.frontend.ports|length)==1 and $s.frontend.ports[0].host_ip=="127.0.0.1" end) and
        ($s.server.environment.AUTH_MODE==(if $auth=="evaluation" then "disabled" else $auth end)) and
        ($s.server.secrets|length)==(if $auth=="oidc" then 4 else 2 end) and
        ([$s|to_entries[]|select(any(.value.secrets[]?; .source=="push_event"))|.key]==["server"]) and
        all($s|to_entries[]|select(.key=="server" or .key=="worker" or .key=="mcp"); .value.depends_on.migrate.condition=="service_completed_successfully") and
        $s.migrate.environment.MIGRATION_SCHEMA_TARGET=="62" and $s.worker.environment.WORKER_MOUNT_DOCKER_SOCKET=="false" and
        any($s.worker.volumes[]; .type=="bind" and .source==.target and .target==$s.worker.environment.WORKER_EXECUTION_WORKSPACE_ROOT) and
        ([$s|to_entries[]|select(any(.value.volumes[]?;.target=="/var/run/docker.sock"))|.key]==["worker"])' >/dev/null
    done
  done
done
if env -u COYOTE_MIGRATE_IMAGE docker compose --env-file /dev/null -f docker-compose.prod.yml config --quiet 2>/dev/null; then exit 1; fi
printf 'Passed 12 database/auth/MCP render combinations and missing-image rejection.\n'

export repo=$PWD
real_docker=$(command -v docker)
scratch=$(mktemp -d "${TMPDIR:-/tmp}/coyote-installer-XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
cd "$scratch"
mkdir bin
export FIXTURE="$scratch/manifest.json" PATH="$scratch/bin:$PATH"
cat > bin/curl <<'SH'
#!/bin/sh
while [ "$#" -gt 3 ]; do shift; done
case "$1" in
  */releases/1.2.3.json) cp "$FIXTURE" "$3";;
  https://raw.githubusercontent.com/radiation/coyote-ci/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/*)
    [ "${FAIL_ASSETS:-}" != yes ] || exit 22
    cp "$repo/${1#*/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/}" "$3";;
  *) exit 1;;
esac
SH
cat > bin/docker <<'SH'
#!/bin/sh
case "$*" in 'buildx imagetools inspect --raw '*@sha256:*) ;; *) exit 1;; esac
printf '{"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"linux","architecture":"%s"}}]}\n' "${TEST_ARCH:-arm64}"
SH
chmod +x bin/*
jq -n --arg digest "$digest" '
  {commit:("a"*40),created_at:"2026-01-01T00:00:00Z"} as $source |
  {release:"1.2.3",schema_version:3,assembly:{build_id:"1",source:$source},
   components:(["frontend","worker","server","mcp","migrate"]|map({key:.,value:{version:"1.2.3",image:("registry.example/"+.+"@sha256:"+$digest),build:{id:"1",source:$source}}})|from_entries),
   helm:{name:"coyote-ci",version:"1.2.3",repository:"oci://registry.example/charts",digest:("sha256:"+$digest)},
   compatibility:{maintenance:"active",schema_target:"62"},cli_artifacts:{"linux-arm64":{filename:"cli",url:"https://example.org/cli",size:1,sha256:$digest,build_id:"1"}}}' > good.json
install_release() { sh "$repo/deploy/compose/install-assets.sh" 1.2.3; }
for invalid in 'del(.components.worker)' '.release="2.0.0"' '.components.server.image="example.org/server:latest"' '.assembly.source.commit="main"' '.compatibility.schema_target="0"'; do
  jq "$invalid" good.json > "$FIXTURE"
  if install_release 2>/dev/null || [[ -e releases/1.2.3 ]]; then exit 1; fi
done
cp good.json "$FIXTURE"
if TEST_ARCH=386 install_release 2>/dev/null || FAIL_ASSETS=yes install_release 2>/dev/null; then exit 1; fi
install_release
cmp good.json releases/1.2.3/manifest.json
R=$scratch/releases/1.2.3
SITE=$scratch/site
sh "$R/install-assets.sh" init
grep -Eq '^[0-9a-f]{64}$' site/secrets/push_event
startup=$("$real_docker" compose -f "$R/docker-compose.prod.yml" config --format json | jq -r '
  .services.server.command[0] | gsub("\\$\\$";"$") | sub("/run/secrets/push_event";"fixture-push-event") | sub("exec /app/server";"exec printenv PUSH_EVENT_SECRET")')
push_start() {
  env -u PUSH_EVENT_SECRET AUTH_MODE=oidc BOOTSTRAP_ADMIN_EMAILS=operator@example.org OIDC_CLIENT_ID=test OIDC_ISSUER_URL=https://issuer.example COYOTE_PUBLIC_URL=https://site.example sh -ec "$startup"
}
if push_start >/dev/null 2>&1; then exit 1; fi
for invalid in '' a "$(printf '%064d' 0 | tr 0 z)"; do
  printf '%s' "$invalid" > fixture-push-event
  if push_start >/dev/null 2>&1; then exit 1; fi
done
cp site/secrets/push_event fixture-push-event
[[ $(push_start) == "$(cat site/secrets/push_event)" ]]
tree=https://github.com/radiation/coyote-ci/blob/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
links=$(grep -Eo '\]\([^)]+\)' "$R/single-host-compose.md")
while IFS= read -r link; do
  target=${link:2:${#link}-3}
  [[ $target == "$tree/"* ]] || exit 1
  path=${target#"$tree/"}
  [[ -f "$repo/${path%%#*}" ]] || exit 1
  if [[ $path == *'#'* ]]; then
    [[ $path == 'backend/README.md#identity-sessions-and-access' ]] || exit 1
    grep -Fxq '## Identity, sessions and access' "$repo/backend/README.md"
  fi
done <<< "$links"
sed -n '/^dc() (/,/^)/p' "$R/single-host-compose.md" > dc.sh
source ./dc.sh
docker() { "$real_docker" "$@"; }
export MIGRATION_SCHEMA_TARGET=999
dc --profile mcp config --format json | jq -e --slurpfile manifest good.json '
  .services as $services | all($manifest[0].components|to_entries[]; $services[.key].image==.value.image) and
  $services.migrate.environment.MIGRATION_SCHEMA_TARGET==$manifest[0].compatibility.schema_target' >/dev/null
[[ $(wc -l < releases/1.2.3/release.env) -eq 6 ]]
if install_release 2>/dev/null; then exit 1; fi
printf 'Passed release lock, exact commit, negative input, partial download and overwrite checks.\n'
