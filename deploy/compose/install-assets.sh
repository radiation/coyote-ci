#!/bin/sh
set -eu
umask 077
die() { printf '%s\n' "$*" >&2; exit 1; }
get() { curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --max-time 60 "$1" -o "$2" && [ -s "$2" ] || die "missing or empty asset: $1"; }

if [ "${1:-}" = init ]; then
  [ "$#" = 1 ] || die 'usage: sh install-assets.sh init'
  mkdir site || die 'site already exists; refusing to replace settings or secrets'
  site=$(cd site && pwd -P)
  mkdir "$site/secrets" "$site/workspaces"
  openssl rand -hex 32 > "$site/secrets/postgres_password"
  printf 'postgres://coyote:%s@db:5432/coyote_ci?sslmode=disable\n' "$(cat "$site/secrets/postgres_password")" > "$site/secrets/database_url"
  openssl rand -hex 32 > "$site/secrets/session"
  openssl rand -hex 32 > "$site/secrets/push_event"
  chmod 444 "$site/secrets/database_url"
  printf 'SITE_DIR=%s\nWORKSPACE_ROOT=%s/workspaces\nWEB_PORT=3000\n' "$site" "$site" > "$site/site.env"
  exit 0
fi

[ "$#" = 1 ] || die 'usage: sh install-assets.sh VERSION | init'
version=$1
printf '%s\n' "$version" | jq -Re 'test("^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\\+[0-9A-Za-z.-]+)?\\z")' >/dev/null || die 'invalid release version'
case "$version" in *[!A-Za-z0-9.+-]*) die 'invalid release version';; esac
mkdir -p releases
dest=releases/$version
mkdir "$dest" || die "refusing to overwrite $dest"
trap 'rm -rf -- "$dest"' EXIT
trap 'exit 1' HUP INT TERM
get "https://storage.googleapis.com/bryanchoate-coyote-ci-releases/releases/$version.json" "$dest/manifest.json"
jq -e --arg version "$version" '
  def sha: type=="string" and test("^[0-9a-f]{40}([0-9a-f]{24})?\\z");
  def source: keys==["commit","created_at"] and (.commit|sha) and (.created_at|type=="string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T"));
  def nonempty: type=="string" and length>0;
  keys==["assembly","cli_artifacts","compatibility","components","helm","release","schema_version"] and
  .schema_version==3 and .release==$version and (.assembly|keys==["build_id","source"]) and (.assembly.build_id|nonempty) and (.assembly.source|source) and
  (.components|keys==["frontend","mcp","migrate","server","worker"]) and
   all(.components[]; keys==["build","image","version"] and (.version|type=="string" and test("^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*)?(?:\\+[0-9A-Za-z-]+(?:\\.[0-9A-Za-z-]+)*)?\\z")) and (.build|keys==["id","source"]) and (.build.id|nonempty) and (.build.source|source) and
    (.image|test("^[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+@sha256:[a-f0-9]{64}\\z"))) and
  .helm.name=="coyote-ci" and .helm.version==$version and (.helm.repository|startswith("oci://")) and
  (.helm.digest|test("^sha256:[0-9a-f]{64}\\z")) and (.cli_artifacts|type=="object" and length>0) and
  all(.cli_artifacts[]; (.filename|nonempty) and (.url|test("^https?://[^?#]+\\z")) and (.size|type=="number" and .>0 and .==floor) and (.sha256|test("^[0-9a-f]{64}\\z")) and (.build_id|nonempty)) and
  (.compatibility.schema_target|test("^[1-9][0-9]*\\z")) and
  (.compatibility.maintenance|IN("active","maintenance","end-of-life"))' "$dest/manifest.json" >/dev/null || die 'invalid or mismatched V3 product manifest'
for component in server frontend worker migrate mcp; do
  image=$(jq -er --arg key "$component" '.components[$key].image' "$dest/manifest.json")
  docker buildx imagetools inspect --raw "$image" > "$dest/index.json" || die "cannot resolve $component index"
  jq -e '(.mediaType|IN("application/vnd.oci.image.index.v1+json","application/vnd.docker.distribution.manifest.list.v2+json")) and ([.manifests[].platform|select(.os=="linux")|.architecture]|contains(["amd64","arm64"]))' "$dest/index.json" >/dev/null || die "missing amd64/arm64 index for $component"
done
rm "$dest/index.json"
commit=$(jq -r '.assembly.source.commit' "$dest/manifest.json")
base=https://raw.githubusercontent.com/radiation/coyote-ci/$commit
for asset in docker-compose.prod.yml deploy/compose/postgres.yml deploy/compose/evaluation.yml deploy/compose/header.yml deploy/compose/install-assets.sh deploy/compose/site.env.example scripts/prod-smoke.sh deploy/docs/single-host-compose.md; do
  get "$base/$asset" "$dest/${asset##*/}"
done
guide=$dest/single-host-compose.md
tree=https://github.com/radiation/coyote-ci/blob/$commit
sed -E -e "s|\]\(\.\./\.\./|]($tree/|g" -e "s|\]\(([a-z][a-z-]+\.md)\)|]($tree/deploy/docs/\1)|g" "$guide" > "$guide.tmp"
mv "$guide.tmp" "$guide"
jq -r '.components|to_entries[]|"COYOTE_\(.key|ascii_upcase)_IMAGE=\(.value.image)"' "$dest/manifest.json" > "$dest/release.env"
jq -r '"MIGRATION_SCHEMA_TARGET=\(.compatibility.schema_target)"' "$dest/manifest.json" >> "$dest/release.env"
trap - EXIT HUP INT TERM
printf 'Installed %s in %s (source %s)\n' "$version" "$dest" "$commit"
