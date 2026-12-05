#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
temp_dir="$(mktemp -d)"

cleanup() {
  rm -rf "$temp_dir"
}
trap cleanup EXIT

require_command() {
  command -v "$1" >/dev/null 2>&1 || { echo "$1 is required" >&2; exit 1; }
}

expect_template_failure() {
  local name="$1"
  local chart="$2"
  local namespace="$3"
  local values="$4"
  local override="$5"

  if helm template "$name" "$chart" --namespace "$namespace" --values "$values" --values "$override" >/dev/null 2>&1; then
    echo "expected Helm template validation failure for $name" >&2
    exit 1
  fi
}

require_command helm
require_command ruby

control_values="$repo_root/deploy/helm/examples/gke-staging-control-plane-values.yaml"
production_control_values="$repo_root/deploy/helm/examples/gke-production-control-plane-values.yaml"
production_worker_values="$repo_root/deploy/helm/examples/gke-production-unified-worker-values.yaml"

helm template coyote-ci "$repo_root/deploy/helm/coyote-ci" --namespace coyote-ci --values "$production_control_values" --values "$production_worker_values" >"$temp_dir/production-worker.yaml"
if grep -q CLOUD_BUILD_MACHINE_TYPE "$temp_dir/production-worker.yaml"; then
  echo "unset Cloud Build machine type must not be rendered" >&2
  exit 1
fi
helm template coyote-ci "$repo_root/deploy/helm/coyote-ci" --namespace coyote-ci --values "$production_control_values" --values "$production_worker_values" --set-string cloudBuild.machineType=E2_HIGHCPU_8 >"$temp_dir/machine-type.yaml"
ruby -ryaml - "$temp_dir/machine-type.yaml" <<'RUBY'
matches = []
YAML.load_stream(File.read(ARGV.fetch(0))).compact.each do |doc|
  pod = doc.dig("spec", "template", "spec") || {}
  (Array(pod["containers"]) + Array(pod["initContainers"])).each do |container|
    Array(container["env"]).each do |env|
      matches << [doc.dig("metadata", "name"), container["name"], env["value"]] if env["name"] == "CLOUD_BUILD_MACHINE_TYPE"
    end
  end
end
abort "unexpected Cloud Build machine type placement: #{matches.inspect}" unless matches == [["coyote-kubernetes-worker", "worker", "E2_HIGHCPU_8"]]
RUBY
ruby -ryaml - "$temp_dir/production-worker.yaml" <<'RUBY'
documents = YAML.load_stream(File.read(ARGV.fetch(0))).compact
identities = documents.map { |document| [document["kind"], document.dig("metadata", "namespace"), document.dig("metadata", "name")] }
abort "shared-namespace worker must not render duplicate resources" unless identities.uniq == identities
worker = documents.find { |document| document.dig("metadata", "name") == "coyote-kubernetes-worker" && document["kind"] == "Deployment" } or abort "production worker deployment is missing"
helper_image = worker.dig("spec", "template", "spec", "containers")&.find { |container| container["name"] == "worker" }&.fetch("env")&.find { |env| env["name"] == "WORKER_KUBERNETES_HELPER_IMAGE" }&.fetch("value")
abort "production helper image must use the worker image by default" unless helper_image == worker.dig("spec", "template", "spec", "containers")&.find { |container| container["name"] == "worker" }&.fetch("image")
RUBY

cat >"$temp_dir/shared-namespace-without-opt-in.yaml" <<'EOF'
executionNamespace: coyote-ci
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/shared-namespace-without-opt-in.yaml"

cat >"$temp_dir/missing-namespace.yaml" <<'EOF'
namespace: mismatched-namespace
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/missing-namespace.yaml"

cat >"$temp_dir/invalid-image.yaml" <<'EOF'
images:
  server: example.invalid/coyote-server:mutable
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/invalid-image.yaml"

cat >"$temp_dir/incomplete-oidc.yaml" <<'EOF'
auth:
  oidc:
    issuerURL: ""
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/incomplete-oidc.yaml"

cat >"$temp_dir/incomplete-gateway.yaml" <<'EOF'
gateway:
  enabled: true
  addressName: ""
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/incomplete-gateway.yaml"

cat >"$temp_dir/invalid-mcp-image.yaml" <<'EOF'
mcp:
  enabled: true
images:
  mcp: example.invalid/coyote-mcp:mutable
serviceAccounts:
  mcp:
    name: coyote-mcp
    gsaEmail: coyote-gke-mcp@example-project.iam.gserviceaccount.com
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/invalid-mcp-image.yaml"

cat >"$temp_dir/invalid-mcp-auth.yaml" <<'EOF'
mcp:
  enabled: true
  auth:
    allowDisabledAuth: true
images:
  mcp: example.invalid/coyote-mcp@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
serviceAccounts:
  mcp:
    name: coyote-mcp
    gsaEmail: coyote-gke-mcp@example-project.iam.gserviceaccount.com
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/invalid-mcp-auth.yaml"

cat >"$temp_dir/disabled-auth-mcp.yaml" <<'EOF'
auth:
  mode: disabled
mcp:
  enabled: true
images:
  mcp: example.invalid/coyote-mcp@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
serviceAccounts:
  mcp:
    name: coyote-mcp
    gsaEmail: coyote-gke-mcp@example-project.iam.gserviceaccount.com
EOF
expect_template_failure coyote-ci "$repo_root/deploy/helm/coyote-ci" coyote-ci "$control_values" "$temp_dir/disabled-auth-mcp.yaml"

cat >"$temp_dir/mcp-enabled.yaml" <<'EOF'
mcp:
  enabled: true
  replicas: 2
  auth:
    allowedOrigins: ["https://mcp.example.invalid"]
images:
  mcp: example.invalid/coyote-mcp@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
serviceAccounts:
  mcp:
    name: coyote-mcp
    gsaEmail: coyote-gke-mcp@example-project.iam.gserviceaccount.com
EOF
helm template coyote-ci "$repo_root/deploy/helm/coyote-ci" --namespace coyote-ci --values "$control_values" --values "$temp_dir/mcp-enabled.yaml" >"$temp_dir/mcp-enabled-render.yaml"
ruby -ryaml - "$temp_dir/mcp-enabled-render.yaml" <<'RUBY'
documents = YAML.load_stream(File.read(ARGV.fetch(0))).compact
index = documents.each_with_object({}) { |document, result| result[[document.fetch("kind"), document.dig("metadata", "name")]] = document }
deployment = index.fetch(["Deployment", "coyote-mcp"])
service = index.fetch(["Service", "coyote-mcp"])
account = index.fetch(["ServiceAccount", "coyote-mcp"])
secrets = index.fetch(["SecretProviderClass", "coyote-mcp-secrets"])
abort "MCP replicas did not render" unless deployment.dig("spec", "replicas") == 2
abort "MCP image is not digest-pinned" unless deployment.dig("spec", "template", "spec", "containers", 0, "image")&.include?("@sha256:")
abort "MCP service must be ClusterIP without session affinity" unless service.dig("spec", "type") == "ClusterIP" && service.dig("spec", "sessionAffinity") == "None"
abort "MCP probes are missing" unless deployment.dig("spec", "template", "spec", "containers", 0, "livenessProbe", "httpGet", "path") == "/healthz" && deployment.dig("spec", "template", "spec", "containers", 0, "readinessProbe", "httpGet", "path") == "/readyz"
abort "MCP pod must mount its service-account token for Workload Identity" unless deployment.dig("spec", "template", "spec", "automountServiceAccountToken") == true
abort "MCP security context is incomplete" unless deployment.dig("spec", "template", "spec", "containers", 0, "securityContext", "readOnlyRootFilesystem") == true
abort "MCP service account was not rendered" unless account.dig("metadata", "annotations", "iam.gke.io/gcp-service-account")
abort "MCP secret provider must only mount the database URL" unless YAML.load(secrets.dig("spec", "parameters", "secrets")).map { |item| item["path"] } == ["database-url"]
abort "MCP must not render Kubernetes RBAC" if documents.any? { |document| ["Role", "RoleBinding", "ClusterRole", "ClusterRoleBinding"].include?(document["kind"]) && document.dig("metadata", "name")&.include?("mcp") }
RUBY

cat >"$temp_dir/release-overlay.yaml" <<'EOF'
release:
  version: 2.5.1
  channel: stable
  manifestDigest: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
images:
  server: example.invalid/coyote-server@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  frontend: example.invalid/coyote-frontend@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  worker: example.invalid/coyote-worker@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
  migrate: example.invalid/coyote-migrate@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
EOF
helm template coyote-ci "$repo_root/deploy/helm/coyote-ci" --namespace coyote-ci --values "$control_values" --values "$temp_dir/release-overlay.yaml" >/dev/null

ruby -ryaml -rjson -ropen3 - "$repo_root" <<'RUBY'
root = ARGV.fetch(0)

def render(root, overrides: {}, failure: nil, gke: false, release: "portable", namespace: nil, upgrade: false)
  namespace ||= gke ? "coyote-ci" : "portable-control"
  example = gke ? "gke-staging-control-plane" : "generic-control-plane"
  output, error, result = Open3.capture3("helm", "template", release, "#{root}/deploy/helm/coyote-ci",
    "--namespace", namespace, "--values", "#{root}/deploy/helm/examples/#{example}-values.yaml",
    "--values", "-", *(upgrade ? ["--is-upgrade"] : []), stdin_data: JSON.generate({"namespace" => namespace}.merge(overrides)))
  if failure
    abort "expected failure containing #{failure.inspect}: #{error}" if result.success? || !error.include?(failure)
    return
  end
  abort error unless result.success?
  if !gke && output.match?(/secrets-store|cloud-sql|iam\.gke|GOOGLE_|CLOUD_BUILD_|_GCS_|SecretProviderClass|networking\.gke/)
    abort "generic render contains cloud integration"
  end
  documents = YAML.load_stream(output).compact
  abort "credential values must not be rendered" if documents.any? { |doc| doc["kind"] == "Secret" }
  documents.each do |document|
    next if document["kind"].start_with?("Cluster")
    abort "incorrect namespace" unless document.dig("metadata", "namespace") == namespace
  end
  documents
end

def resource(documents, kind, name)
  documents.find { |doc| doc["kind"] == kind && doc.dig("metadata", "name") == name } or abort "missing #{kind}/#{name}"
end

control = render(root)
migration = resource(control, "Job", "coyote-migrate-portable-1")
abort "migration must precede ordinary resources" unless migration.dig("metadata", "annotations", "helm.sh/hook") == "pre-install,pre-upgrade"
abort "MCP must be disabled by default" if control.any? { |doc| doc["kind"] == "Deployment" && doc.dig("metadata", "name") == "coyote-mcp" }
gke = render(root, gke: true)
gke_migration = resource(gke, "Job", "coyote-migrate-portable-1")
upgrade_migration = resource(render(root, gke: true, upgrade: true), "Job", "coyote-migrate-portable-1")
abort "install and upgrade migration specifications differ" unless gke_migration["spec"] == upgrade_migration["spec"]
[[control, migration], [gke, gke_migration]].each do |documents, job|
  prerequisites = [["ServiceAccount", "coyote-migrate", "-30"], ["Job", job.dig("metadata", "name"), "-10"]]
  prerequisites << ["SecretProviderClass", "coyote-migrate-secrets", "-20"] if documents == gke
  prerequisites.each do |kind, name, weight|
    annotations = resource(documents, kind, name).dig("metadata", "annotations")
    abort "incorrect migration hook ordering" unless annotations["helm.sh/hook"] == "pre-install,pre-upgrade" && annotations["helm.sh/hook-weight"] == weight
    abort "hook must retain failure evidence and prerequisites" unless annotations["helm.sh/hook-delete-policy"] == "before-hook-creation"
  end
  abort "migration deadline missing" unless job.dig("spec", "activeDeadlineSeconds") == 600
  abort "automatic retry must be disabled" unless job.dig("spec", "backoffLimit") == 0
  pod = job.dig("spec", "template", "spec")
  abort "migrator identity incorrect" unless pod["serviceAccountName"] == "coyote-migrate"
  container = pod.fetch("containers").find { |entry| entry["name"] == "migrate" }
  abort "migration image must be digest-pinned" unless container.fetch("image").match?(/@sha256:[a-f0-9]{64}\z/)
  abort "migration must mount its database URL" unless container.fetch("volumeMounts").any? { |mount| mount["name"] == "database-url" }
end
proxy = gke_migration.dig("spec", "template", "spec", "initContainers").find { |entry| entry["name"] == "cloud-sql-proxy" }
abort "native proxy sidecar/startup gate missing" unless proxy && proxy["restartPolicy"] == "Always" && proxy.dig("startupProbe", "exec", "command").include?("wait") && proxy["args"].include?("--health-check")
secrets = resource(gke, "SecretProviderClass", "coyote-migrate-secrets")
abort "migrator CSI must expose only the database URL" unless YAML.load(secrets.dig("spec", "parameters", "secrets")).map { |entry| entry["path"] } == ["database-url"]

long_release = "install-" + "a" * 44
long_namespace = "namespace-" + "n" * 52
identities = [["install-one", "install-control"], ["install-two", "install-control"], ["install-one", "another-control"], [long_release + "a", long_namespace + "a"], [long_release + "b", long_namespace + "b"], [long_release + "a", long_namespace + "a"]]
names = identities.map do |release, namespace|
  documents = render(root, gke: true, release: release, namespace: namespace, overrides: {"rbac" => {"tokenReviewNameOverride" => ""}})
  role = documents.find { |doc| doc["kind"] == "ClusterRole" } or abort "TokenReview role missing"
  name = role.dig("metadata", "name")
  binding = resource(documents, "ClusterRoleBinding", name)
  abort "TokenReview roleRef must match the resolved role name" unless binding.dig("roleRef", "name") == name
  abort "TokenReview name must be a DNS label at most 63 characters" unless name.match?(/\A[a-z0-9]([-a-z0-9]*[a-z0-9])?\z/) && name.length <= 63
  abort "long TokenReview name must preserve the hash suffix" if release.length > 50 && !name.match?(/-[a-f0-9]{8}-tokenreview\z/)
  name
end
abort "TokenReview identities must remain distinct" unless names.first(5).uniq.length == 5
abort "long TokenReview name must remain stable" unless names[3] == names[5]
render(root, overrides: {"compatibility" => {"schema_target" => ""}}, failure: "schema_target")
render(root, overrides: {"migration" => {"render" => false}}, failure: "render")
render(root, overrides: {"migration" => {"activeDeadlineSeconds" => 30}}, failure: "activeDeadlineSeconds")
render(root, overrides: {"release" => {"version" => "1.0.0"}, "migration" => {"sourceVersion" => "2.0.0"}}, failure: "downgrades")
[["0.0.16", false, false], ["0.0.16", true, true], ["", true, false]].each do |source, approved, expected|
  overrides = {"release" => {"version" => "0.0.19"}, "migration" => {"sourceVersion" => source, "onlineUpgradeApproved" => approved}}
  overrides["compatibility"] = {"upgrade_from" => ">=0.0.11 <0.0.12"} unless approved
  documents = render(root, overrides: overrides)
  job = documents.find { |doc| doc["kind"] == "Job" }
  env = job.fetch("spec").fetch("template").fetch("spec").fetch("containers").first.fetch("env")
  abort "unexpected online migration approval" unless env.find { |entry| entry["name"] == "MIGRATION_ONLINE_APPROVED" }.fetch("value") == expected.to_s
end
deployment = resource(control, "Deployment", "coyote-server")
pod = deployment.dig("spec", "template", "spec")
abort "filesystem server requires Recreate" unless deployment.dig("spec", "strategy", "type") == "Recreate"
abort "filesystem ownership must be non-root" unless pod.dig("securityContext", "runAsNonRoot") && pod.dig("securityContext", "runAsUser") == 10001 && pod.dig("securityContext", "fsGroup") == 10001
mount = pod.fetch("containers").first.fetch("volumeMounts").find { |entry| entry["name"] == "data" }
abort "durable mount is missing" unless mount["mountPath"] == "/var/lib/coyote"
volume = pod.fetch("volumes").find { |entry| entry["name"] == "data" }
claim = resource(control, "PersistentVolumeClaim", volume.dig("persistentVolumeClaim", "claimName"))
abort "PVC must be retained" unless claim.dig("metadata", "annotations", "helm.sh/resource-policy") == "keep"
abort "PVC access mode incorrect" unless claim.dig("spec", "accessModes") == ["ReadWriteOnce"]
abort "default storage class must be omitted" if claim.fetch("spec").key?("storageClassName")
config = resource(control, "ConfigMap", "coyote-control-plane").fetch("data")
%w[ARTIFACT_STORAGE_ROOT WORKER_CACHE_STORAGE_ROOT COYOTE_WORKSPACE_REVISION_STORAGE_ROOT].each do |key|
  abort "#{key} is not persistent" unless config.fetch(key).start_with?(mount["mountPath"] + "/")
end
references = pod.fetch("volumes").find { |entry| entry["name"] == "control-plane-secrets" }.dig("projected", "sources")
abort "server must project four selected keys" unless references.length == 4 && references.all? { |entry| entry.dig("secret", "items").length == 1 }
database = references.find { |entry| entry.dig("secret", "name") == "coyote-database" }
abort "database Secret selection incorrect" unless database.dig("secret", "items") == [{"key" => "url", "path" => "database-url"}]

extras = render(root, overrides: {"serviceAccounts" => {"server" => {"annotations" => {"example.org/identity" => "server"}}}, "server" => {"extraEnvSecrets" => {"GITHUB_STATUS_TOKEN" => {"name" => "github", "key" => "token"}}}})
abort "custom annotations missing" unless resource(extras, "ServiceAccount", "coyote-server").dig("metadata", "annotations", "example.org/identity") == "server"
env = resource(extras, "Deployment", "coyote-server").dig("spec", "template", "spec", "containers").first.fetch("env")
abort "extra credential must use secretKeyRef" unless env.find { |entry| entry["name"] == "GITHUB_STATUS_TOKEN" }&.dig("valueFrom", "secretKeyRef") == {"name" => "github", "key" => "token"}

existing = render(root, overrides: {"storage" => {"filesystem" => {"existingClaim" => "operator-data"}}})
abort "existing claim must not be managed" if existing.any? { |doc| doc["kind"] == "PersistentVolumeClaim" }
existing_volumes = resource(existing, "Deployment", "coyote-server").dig("spec", "template", "spec", "volumes")
abort "existing claim not mounted" unless existing_volumes.any? { |entry| entry.dig("persistentVolumeClaim", "claimName") == "operator-data" }
explicit_class = render(root, overrides: {"storage" => {"filesystem" => {"storageClassName" => "", "accessModes" => ["ReadWriteOncePod"]}}})
abort "explicit empty storage class lost" unless resource(explicit_class, "PersistentVolumeClaim", "coyote-data").dig("spec", "storageClassName") == ""

with_consumers = render(root, overrides: {"mcp" => {"enabled" => true}, "images" => {"mcp" => "example.invalid/mcp@sha256:" + "e" * 64}})
[["Job", "coyote-migrate-portable-1"], ["Deployment", "coyote-mcp"]].each do |kind, name|
  consumer = resource(with_consumers, kind, name).dig("spec", "template", "spec")
  abort "#{name} must not mount a service-account token" unless consumer["automountServiceAccountToken"] == false
  abort "#{name} must not run a proxy" if consumer["initContainers"] || consumer.fetch("containers").length != 1
  sources = consumer.fetch("volumes").first.dig("projected", "sources")
  abort "#{name} must receive only the database" unless sources.length == 1 && sources.first.dig("secret", "name") == "coyote-database"
end

%w[databaseUrl workspaceHelperCapability oidcClient session].each do |key|
  %w[name key].each do |field|
    render(root, overrides: {"secrets" => {"existingSecrets" => {key => {field => ""}}}}, failure: "requires name and key")
  end
end
[
  [{"server" => {"replicas" => 2}}, "at most one"],
  [{"server" => {"replicasManagedExternally" => true}}, "at most one"],
  [{"storage" => {"provider" => "s3"}}, "storage/provider"],
  [{"storage" => {"filesystem" => {"accessModes" => ["ReadWriteMany"]}}}, "accessModes"],
  [{"storage" => {"filesystem" => {"securityContext" => {"runAsUser" => 0}}}}, "runAsUser"],
  [{"storage" => {"provider" => "gcs"}}, "bucket is required"],
  [{"cloudSql" => {"enabled" => true}}, "requires GKE workload identity"],
  [{"gke" => {"secretManagerCSI" => {"enabled" => true}}}, "explicit gke.enabled"],
  [{"serviceAccounts" => {"mcp" => {"gsaEmail" => "legacy@example.invalid"}}}, "opt-ins"],
  [{"secrets" => {"existingSecrets" => {"databaseUrl" => {"value" => "must-not-render"}}}}, "additional properties"],
  [{"server" => {"extraEnvSecrets" => {"DATABASE_URL_FILE" => {"name" => "db", "key" => "url"}}}}, "must not override"]
].each { |overrides, failure| render(root, overrides: overrides, failure: failure) }
render(root, gke: true, overrides: {"cloudSql" => {"enabled" => false}}, failure: "explicit cloudSql.enabled")
render(root, gke: true, overrides: {"gke" => {"workloadIdentity" => {"enabled" => false}}}, failure: "workload identity")
render(root, gke: true, overrides: {"gke" => {"secretManagerCSI" => {"enabled" => false}}}, failure: "CSI opt-ins")
render(root, gke: true, overrides: {"storage" => {"provider" => "filesystem"}, "server" => {"replicasManagedExternally" => false}}, failure: "explicit storage.provider=gcs")
puts "Portable Helm configuration tests passed"
RUBY

echo "Helm schema-negative tests passed"

ruby -ryaml -rjson -ropen3 - "$repo_root" <<'RUBY'
root = ARGV.fetch(0)
def unified(root, overrides = {}, failure: nil, upgrade: false)
  output, error, result = Open3.capture3("helm", "template", "portable", "#{root}/deploy/helm/coyote-ci",
    "--namespace", "portable-control", "--values", "#{root}/deploy/helm/examples/generic-values.yaml",
    "--values", "-", *(upgrade ? ["--is-upgrade"] : []), stdin_data: JSON.generate(overrides))
  if failure
    abort "expected #{failure.inspect}: #{error}" if result.success? || !error.include?(failure)
    return
  end
  abort error unless result.success?
  abort "generic unified render contains cloud integration" if output.match?(/secrets-store|cloud-sql|iam\.gke|GOOGLE_|CLOUD_BUILD_|_GCS_|SecretProviderClass|networking\.gke/)
  documents = YAML.load_stream(output).compact
  keys = documents.map { |doc| [doc["kind"], doc.dig("metadata", "namespace"), doc.dig("metadata", "name")] }
  abort "duplicate resource identities" unless keys.uniq == keys
  abort "chart must not own namespaces or native Secrets" if documents.any? { |doc| %w[Namespace Secret].include?(doc["kind"]) }
  documents
end
def find_resource(documents, kind, name, namespace = "portable-execution")
  documents.find { |doc| doc["kind"] == kind && doc.dig("metadata", "name") == name && doc.dig("metadata", "namespace") == namespace } or abort "missing #{namespace}/#{kind}/#{name}"
end
documents = unified(root)
desired = {"worker" => {"replicas" => 2}, "mcp" => {"enabled" => true, "replicas" => 2}, "images" => {"mcp" => "example.invalid/mcp@sha256:" + "e" * 64}}
renders = [false, true].map { |upgrade| unified(root, desired, upgrade: upgrade) }
renders.each do |rendered|
  abort "automatic migration Job missing" unless rendered.count { |doc| doc["kind"] == "Job" && doc.dig("metadata", "annotations", "helm.sh/hook") == "pre-install,pre-upgrade" } == 1
  abort "filesystem PVC must remain ordinary" if find_resource(rendered, "PersistentVolumeClaim", "coyote-data", "portable-control").dig("metadata", "annotations", "helm.sh/hook")
  {"coyote-server" => 1, "coyote-frontend" => 1, "coyote-mcp" => 2, "coyote-kubernetes-worker" => 2}.each do |name, replicas|
    namespace = name == "coyote-kubernetes-worker" ? "portable-execution" : "portable-control"
    deployment = find_resource(rendered, "Deployment", name, namespace)
    abort "#{name} desired replicas changed" unless deployment.dig("spec", "replicas") == replicas
    abort "#{name} must remain ordinary" if deployment.dig("metadata", "annotations", "helm.sh/hook")
  end
end
identities = renders.map { |rendered| rendered.reject { |doc| %w[Job PersistentVolumeClaim].include?(doc["kind"]) }.map { |doc| [doc["kind"], doc.dig("metadata", "namespace").to_s, doc.dig("metadata", "name")] }.sort }
abort "resource names changed between install and upgrade" unless identities[0] == identities[1]
worker = find_resource(documents, "Deployment", "coyote-kubernetes-worker")
abort "worker replicas missing" unless worker.dig("spec", "replicas") == 1
pod = worker.dig("spec", "template", "spec")
abort "worker account incorrect" unless pod["serviceAccountName"] == "coyote-kubernetes-worker"
abort "worker must not mount server PVC" if pod.fetch("volumes").any? { |volume| volume.key?("persistentVolumeClaim") }
abort "worker must mount only its database" unless pod.fetch("volumes").length == 1 && pod.fetch("volumes").first.dig("secret", "items") == [{"key" => "url", "path" => "database-url"}]
env = pod.fetch("containers").first.fetch("env").to_h { |entry| [entry["name"], entry["value"]] }
abort "incorrect runtime namespace/helper" unless env["WORKER_KUBERNETES_NAMESPACE"] == "portable-execution" && env["COYOTE_WORKSPACE_HELPER_SERVICE_ACCOUNT"] == "coyote-workspace-helper"
abort "helper must use the release worker image" unless env["WORKER_KUBERNETES_HELPER_IMAGE"] == pod.fetch("containers").first.fetch("image")
abort "incorrect internal API URL" unless find_resource(documents, "ConfigMap", "coyote-worker").dig("data", "WORKER_KUBERNETES_INTERNAL_API_URL") == "http://coyote-server.portable-control.svc.cluster.local:8080"
abort "helper must not have cloud identity" if find_resource(documents, "ServiceAccount", "coyote-workspace-helper").fetch("metadata").key?("annotations")
worker_rules = find_resource(documents, "Role", "coyote-kubernetes-worker").fetch("rules")
abort "worker RBAC changed" unless worker_rules == [
  {"apiGroups" => ["batch"], "resources" => ["jobs"], "verbs" => %w[get list watch create delete]},
  {"apiGroups" => [""], "resources" => ["pods"], "verbs" => %w[get list watch]},
  {"apiGroups" => [""], "resources" => ["pods/log"], "verbs" => ["get"]}]
%w[coyote-workspace-helper coyote-server-workspace-verifier].each do |name|
  abort "excessive helper/verifier RBAC" unless find_resource(documents, "Role", name).fetch("rules") == [{"apiGroups" => [""], "resources" => ["pods"], "verbs" => ["get"]}]
end
verifier = find_resource(documents, "RoleBinding", "coyote-server-workspace-verifier")
abort "verifier subject incorrect" unless verifier["subjects"] == [{"kind" => "ServiceAccount", "name" => "coyote-server", "namespace" => "portable-control"}]
documents.select { |doc| %w[RoleBinding ClusterRoleBinding].include?(doc["kind"]) }.each do |binding|
  binding.fetch("subjects").each do |subject|
    next unless %w[coyote-kubernetes-worker coyote-workspace-helper].include?(subject["name"])
    abort "execution identity escaped namespace" unless binding["kind"] == "RoleBinding" && binding.dig("metadata", "namespace") == "portable-execution" && subject["namespace"] == "portable-execution"
  end
end
disabled = unified(root, {"worker" => {"enabled" => false, "secrets" => {"existingSecrets" => {"databaseUrl" => {"name" => "", "key" => ""}}}}, "images" => {"worker" => ""}})
abort "disabled worker resources rendered" if disabled.any? { |doc| doc.dig("metadata", "namespace") == "portable-execution" }
abort "disabled worker altered control-plane resources" unless disabled == documents.reject { |doc| doc.dig("metadata", "namespace") == "portable-execution" }
scheduling = {"replicas" => 3, "resources" => {"requests" => {"cpu" => "100m"}}, "nodeSelector" => {"pool" => "workers"}, "affinity" => {"podAntiAffinity" => {"preferredDuringSchedulingIgnoredDuringExecution" => []}}, "tolerations" => [{"key" => "ci", "operator" => "Exists", "effect" => "NoSchedule"}], "extraEnvSecrets" => {"GITHUB_STATUS_TOKEN" => {"name" => "github", "key" => "token"}}}
custom = unified(root, {"worker" => scheduling, "serviceAccounts" => {"worker" => {"name" => "controller", "annotations" => {"example.org/identity" => "worker"}}, "workspaceHelperName" => "helper"}})
custom_worker = find_resource(custom, "Deployment", "coyote-kubernetes-worker")
custom_pod = custom_worker.dig("spec", "template", "spec")
abort "worker replica override missing" unless custom_worker.dig("spec", "replicas") == 3
%w[nodeSelector affinity tolerations].each { |key| abort "#{key} lost" unless custom_pod[key] == scheduling[key] }
abort "worker resources missing" unless custom_pod.fetch("containers").first["resources"] == scheduling["resources"]
abort "worker account override missing" unless custom_pod["serviceAccountName"] == "controller"
abort "worker account annotations missing" unless find_resource(custom, "ServiceAccount", "controller").dig("metadata", "annotations", "example.org/identity") == "worker"
find_resource(custom, "ServiceAccount", "helper")
abort "helper verification name differs" unless find_resource(custom, "ConfigMap", "coyote-control-plane", "portable-control").dig("data", "COYOTE_WORKSPACE_HELPER_SERVICE_ACCOUNT") == "helper"
abort "worker Secret env missing" unless custom_pod.fetch("containers").first.fetch("env").any? { |entry| entry["name"] == "GITHUB_STATUS_TOKEN" && entry.dig("valueFrom", "secretKeyRef") == {"name" => "github", "key" => "token"} }
external = unified(root, {"worker" => {"replicasManagedExternally" => true}})
abort "external worker replicas must be omitted" if find_resource(external, "Deployment", "coyote-kubernetes-worker").fetch("spec").key?("replicas")
renamed = unified(root, {"executionNamespace" => "other-execution"})
find_resource(renamed, "Deployment", "coyote-kubernetes-worker", "other-execution")
[
  [{"images" => {"worker" => "worker:mutable"}}, "images/worker"],
  [{"worker" => {"replicas" => -1}}, "replicas"],
  [{"worker" => {"maxInFlightJobs" => 0}}, "maxInFlightJobs"],
  [{"worker" => {"nodeSelector" => {"pool" => 1}}}, "nodeSelector"],
  [{"worker" => {"tolerations" => {}}}, "tolerations"],
  [{"worker" => {"helperImage" => "untrusted:latest"}}, "additional properties"],
  [{"worker" => {"secrets" => {"existingSecrets" => {"databaseUrl" => {"key" => ""}}}}}, "requires name and key"],
  [{"worker" => {"secrets" => {"project" => "legacy"}}}, "CSI opt-ins"],
  [{"worker" => {"extraEnvSecrets" => {"WORKER_KUBERNETES_NAMESPACE" => {"name" => "secret", "key" => "value"}}}}, "must not override"],
  [{"executionNamespace" => "portable-control"}, "namespaces must differ"],
  [{"serviceAccounts" => {"worker" => {"name" => "coyote-workspace-helper"}}}, "must be separate"],
  [{"serviceAccounts" => {"worker" => {"gsaEmail" => "cloud@example.invalid"}}}, "workload identity"],
  [{"serviceAccounts" => {"worker" => {"annotations" => {"iam.gke.io/gcp-service-account" => "cloud@example.invalid"}}}}, "opt-ins"],
  [{"worker" => {"name" => "coyote-workspace-helper"}}, "conflicts"],
  [{"executionNamespace" => "portable-control", "allowSharedExecutionNamespace" => true, "serviceAccounts" => {"workspaceHelperName" => "coyote-server"}}, "must be separate"],
  [{"executionNamespace" => "portable-control", "allowSharedExecutionNamespace" => true, "serviceAccounts" => {"worker" => {"name" => "coyote-server"}}}, "must be separate"],
  [{"executionNamespace" => "portable-control", "allowSharedExecutionNamespace" => true, "worker" => {"configMapName" => "coyote-control-plane"}}, "conflicts"],
  [{"cloudBuild" => {"enabled" => true}}, "requires GCS"],
  [{"cloudBuild" => {"machineType" => "E2_HIGHCPU_8"}}, "explicit cloudBuild.enabled"],
  [{"cloudBuild" => {"machineType" => "e2_highcpu_8"}}, "machineType"],
  [{"cloudBuild" => {"machineType" => "UNSPECIFIED"}}, "machineType"],
  [{"cloudBuild" => {"project" => "implicit"}}, "explicit cloudBuild.enabled"]
].each { |overrides, failure| unified(root, overrides, failure: failure) }
puts "Unified worker schema, scheduling, Secret and RBAC tests passed"
RUBY
