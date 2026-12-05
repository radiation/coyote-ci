package pipeline

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/radiation/coyote-ci/backend/internal/domain"
)

func TestParse_ValidMinimal(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Lint
    run: golangci-lint run
artifacts:
  - dist/**
  - reports/*.xml
`
	pf, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if pf.Version != 1 {
		t.Errorf("expected version 1, got %d", pf.Version)
	}
	if len(pf.Steps) != 1 {
		t.Fatalf("expected 1 step, got %d", len(pf.Steps))
	}
	if pf.Steps[0].Name != "Lint" {
		t.Errorf("expected step name Lint, got %q", pf.Steps[0].Name)
	}
	if pf.Steps[0].Run != "golangci-lint run" {
		t.Errorf("expected run 'golangci-lint run', got %q", pf.Steps[0].Run)
	}
}

func TestLoadAndResolve_RepositoryPipeline(t *testing.T) {
	data, readErr := os.ReadFile(filepath.Join("..", "..", "..", ".coyote", "pipeline.yml"))
	if readErr != nil {
		t.Fatalf("read repository pipeline: %v", readErr)
	}
	resolved, loadErr := LoadAndResolve(data)
	if loadErr != nil {
		t.Fatalf("load repository pipeline: %v", loadErr)
	}
	if resolved.Cache != nil {
		t.Fatalf("pipeline cache=%#v, want nil", resolved.Cache)
	}

	byName := make(map[string]ResolvedStep, len(resolved.Steps))
	for _, step := range resolved.Steps {
		byName[step.Name] = step
	}
	wantDependencies := map[string][]string{
		"Backend Format Check":  nil,
		"Backend Dependencies":  nil,
		"Frontend Install":      nil,
		"Backend Vet":           {"node-001"},
		"Backend Test":          {"node-001"},
		"Frontend Test":         {"node-002"},
		"Coyote Server Image":   {"node-000", "node-003", "node-004"},
		"Coyote Frontend Image": {"node-005"},
		"Coyote Worker Image":   {"node-000", "node-003", "node-004"},
		"CLI Packages":          {"node-000", "node-003", "node-004"},
		"Coyote MCP Image":      {"node-000", "node-003", "node-004"},
		"Coyote Migrate Image":  {"node-000", "node-003", "node-004"},
		"Release Compatibility": {"node-004"},
		"Helm Package":          {"node-000"},
	}
	if len(resolved.Steps) != len(wantDependencies) {
		t.Fatalf("resolved %d steps, want %d", len(resolved.Steps), len(wantDependencies))
	}
	for offset, name := range []string{"Coyote Server Image", "Coyote Frontend Image", "Coyote Worker Image", "CLI Packages", "Coyote MCP Image", "Coyote Migrate Image"} {
		if got := resolved.Steps[6+offset].Name; got != name {
			t.Fatalf("claim order at index %d: got %q, want %q", 6+offset, got, name)
		}
	}
	for name, want := range wantDependencies {
		step, found := byName[name]
		if !found {
			t.Fatalf("resolved pipeline missing %q", name)
		}
		if strings.Join(step.DependsOnNodeIDs, ",") != strings.Join(want, ",") {
			t.Fatalf("step %q dependencies=%#v, want %#v", name, step.DependsOnNodeIDs, want)
		}
	}
	wantImageTimeouts := map[string]int{
		"Coyote Server Image":   1200,
		"Coyote Frontend Image": 600,
		"Coyote Worker Image":   1200,
		"Coyote MCP Image":      900,
		"Coyote Migrate Image":  900,
	}
	for name, want := range wantImageTimeouts {
		if got := byName[name].TimeoutSeconds; got != want {
			t.Fatalf("step %q timeout=%d, want %d", name, got, want)
		}
	}
	for _, name := range []string{"Backend Format Check", "Backend Dependencies", "Backend Vet", "Backend Test"} {
		if byName[name].Cache == nil || byName[name].Cache.Preset != "go" {
			t.Fatalf("step %q cache=%#v, want Go preset", name, byName[name].Cache)
		}
	}
	for _, name := range []string{"Frontend Install", "Frontend Test"} {
		if byName[name].Cache == nil || byName[name].Cache.Preset != "node" {
			t.Fatalf("step %q cache=%#v, want Node preset", name, byName[name].Cache)
		}
	}
	dependenciesCache := byName["Backend Dependencies"].Cache
	if dependenciesCache.ComponentPolicies["go-module"] != "pull-push" || dependenciesCache.ComponentPolicies["go-build"] != "off" {
		t.Fatalf("unexpected dependency cache policy: %+v", dependenciesCache)
	}
	serverImage := byName["Coyote Server Image"]
	if len(resolved.Release.Images) != 5 || len(resolved.Release.Artifacts) != 11 {
		t.Fatalf("release outputs: %+v", resolved.Release)
	}
	for _, name := range resolved.Release.Images {
		if strings.Join(byName[name].RemoteImageBuild.Platforms, ",") != "linux/amd64,linux/arm64" {
			t.Fatalf("missing release platforms for %s", name)
		}
	}
	for _, name := range resolved.Release.Artifacts {
		producers := 0
		for _, step := range resolved.Steps {
			for _, declaration := range step.ArtifactDecls {
				if declaration.Name == name {
					producers++
				}
			}
		}
		if producers != 1 {
			t.Fatalf("release artifact %s has %d producing steps", name, producers)
		}
	}
	if len(serverImage.RemoteImageBuild.ArtifactInputs) != 0 {
		t.Fatalf("Coyote Server Image artifact inputs=%#v, want none", serverImage.RemoteImageBuild.ArtifactInputs)
	}
	if _, found := byName["List Image Artifacts"]; found {
		t.Fatal("repository pipeline retains redundant List Image Artifacts step")
	}
}

func TestRepositoryCLIPackaging(t *testing.T) {
	data, readErr := os.ReadFile(filepath.Join("..", "..", "..", ".coyote", "pipeline.yml"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	parsed, parseErr := Parse(data)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	var packaging StepDef
	for _, step := range parsed.Steps {
		if step.Name == "CLI Packages" {
			packaging = step
		}
	}
	if packaging.Run == "" || len(packaging.Artifacts.Declarations) != 8 || packaging.TimeoutSeconds == nil || *packaging.TimeoutSeconds != 1800 {
		t.Fatal("CLI packaging must retain its eight outputs and timeout")
	}
	if packaging.Cache == nil || packaging.Cache.Preset != "go" || packaging.Cache.Policy != "off" {
		t.Fatal("CLI packaging must retain cache mounts without restoring or saving unrelated build objects")
	}
	for _, test := range []struct {
		name string
		arch string
		fail string
	}{
		{name: "amd64", arch: "x86_64"},
		{name: "arm64", arch: "aarch64"},
		{name: "arm64 alias", arch: "arm64"},
		{name: "unsupported", arch: "s390x", fail: "architecture"},
		{name: "download failure", arch: "x86_64", fail: "download"},
		{name: "checksum failure", arch: "x86_64", fail: "checksum"},
		{name: "extraction failure", arch: "x86_64", fail: "extract"},
		{name: "build failure", arch: "x86_64", fail: "build"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"bin", "tmp"} {
				if mkdirErr := os.Mkdir(filepath.Join(root, dir), 0o755); mkdirErr != nil {
					t.Fatal(mkdirErr)
				}
			}
			for name, script := range map[string]string{
				"uname": `printf '%s\n' "$HOST_ARCH"`,
				"curl": `test "$6" = "https://github.com/goreleaser/goreleaser/releases/download/v2.12.7/goreleaser_Linux_${EXPECTED_ARCH}.tar.gz"
test "$FAIL_AT" != download
printf archive > "$5"`,
				"sha256sum": `test "$*" = '-c -'
read -r checksum archive
test "$checksum" = "$EXPECTED_SHA"
test -s "$archive"
test "$FAIL_AT" != checksum`,
				"tar": `test "$FAIL_AT" != extract
test "$1" = '-xzf'
test "$3" = '-C'
test "$5" = goreleaser
cp "$PACKAGING_ROOT/tool" "$4/goreleaser"`,
			} {
				if writeErr := os.WriteFile(filepath.Join(root, "bin", name), []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0o700); writeErr != nil {
					t.Fatal(writeErr)
				}
			}
			tool := `#!/bin/sh
set -eu
test "$*" = 'release --config .goreleaser.yml --snapshot --clean --skip=publish --parallelism 1'
touch "$PACKAGING_ROOT/invoked"
test "$FAIL_AT" != build
`
			if writeErr := os.WriteFile(filepath.Join(root, "tool"), []byte(tool), 0o700); writeErr != nil {
				t.Fatal(writeErr)
			}
			expectedArch := "x86_64"
			expectedSHA := "de95c5d1e728e18753c3ddcf02974d63d6432f0a7355a5afa6813971a95a01b8"
			if test.arch == "arm64" || test.arch == "aarch64" {
				expectedArch = "arm64"
				expectedSHA = "7948d8ce09cce3d3a2fff9202eae47d2223958e508f849b340345583bb2c0e1f"
			}
			command := exec.Command("sh", "-c", packaging.Run)
			command.Dir = root
			command.Env = append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"),
				"PACKAGING_ROOT="+root, "TMPDIR="+filepath.Join(root, "tmp"), "HOST_ARCH="+test.arch,
				"EXPECTED_ARCH="+expectedArch, "EXPECTED_SHA="+expectedSHA, "FAIL_AT="+test.fail)
			output, runErr := command.CombinedOutput()
			if (runErr == nil) != (test.fail == "") {
				t.Fatalf("packaging error=%v, output=%s", runErr, output)
			}
			_, statErr := os.Stat(filepath.Join(root, "invoked"))
			wantInvoked := test.fail == "" || test.fail == "build"
			if (statErr == nil) != wantInvoked {
				t.Fatalf("tool invocation=%v, want %v", statErr == nil, wantInvoked)
			}
			entries, entriesErr := os.ReadDir(filepath.Join(root, "tmp"))
			if entriesErr != nil || len(entries) != 0 {
				t.Fatalf("temporary tool files were not cleaned: %v, %v", entries, entriesErr)
			}
		})
	}
}

func TestRepositorySchemaTargetPackaging(t *testing.T) {
	data, readErr := os.ReadFile(filepath.Join("..", "..", "..", ".coyote", "pipeline.yml"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	parsed, parseErr := Parse(data)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	var packaging StepDef
	for _, step := range parsed.Steps {
		if step.Name == "Release Compatibility" {
			packaging = step
		}
	}
	if packaging.Run == "" {
		t.Fatal("missing schema target packaging command")
	}
	for _, test := range []struct {
		name   string
		output string
		exit   string
		valid  bool
	}{
		{name: "matching", output: "60\n", exit: "0", valid: true},
		{name: "mismatch", output: "62\n", exit: "0"},
		{name: "go failure", output: "60\n", exit: "1"},
		{name: "empty", exit: "0"},
		{name: "invalid", output: "not a target\n", exit: "0"},
		{name: "zero", output: "0\n", exit: "0"},
		{name: "noncanonical", output: "057\n", exit: "0"},
		{name: "multiple lines", output: "57\n58\n", exit: "0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, pathErr := filepath.EvalSymlinks(t.TempDir())
			if pathErr != nil {
				t.Fatal(pathErr)
			}
			for _, dir := range []string{"backend", "release", "bin"} {
				if mkdirErr := os.Mkdir(filepath.Join(root, dir), 0o755); mkdirErr != nil {
					t.Fatal(mkdirErr)
				}
			}
			compatibility := []byte(`{"schema_target":"60","upgrade_from":">=0.0.11 <0.0.12","maintenance":"active"}`)
			if writeErr := os.WriteFile(filepath.Join(root, "release", "compatibility.json"), compatibility, 0o600); writeErr != nil {
				t.Fatal(writeErr)
			}
			fakeGo := "#!/bin/sh\n" +
				"test \"$PWD\" = \"$PACKAGING_ROOT/backend\" || exit 2\n" +
				"test \"$*\" = 'run ./cmd/migrate -dir=db/migrations target' || exit 2\n" +
				"printf '%s' \"$TARGET_OUTPUT\"\nexit \"$TARGET_EXIT\"\n"
			if writeErr := os.WriteFile(filepath.Join(root, "bin", "go"), []byte(fakeGo), 0o700); writeErr != nil {
				t.Fatal(writeErr)
			}
			command := exec.Command("sh", "-c", packaging.Run)
			command.Dir = filepath.Join(root, packaging.WorkingDir)
			command.Env = append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"),
				"PACKAGING_ROOT="+root, "TARGET_OUTPUT="+test.output, "TARGET_EXIT="+test.exit, "GOWORK=off")
			output, runErr := command.CombinedOutput()
			if !test.valid {
				if runErr == nil {
					t.Fatalf("invalid target succeeded: %s", output)
				}
				if test.name == "mismatch" && !strings.Contains(string(output), `update release/compatibility.json: schema_target is "60", bundled Goose target is 62`) {
					t.Fatalf("missing mismatch diagnostic: %s", output)
				}
				for _, name := range []string{"schema-target.txt", "compatibility.json"} {
					if _, statErr := os.Stat(filepath.Join(root, "release", "dist", name)); !os.IsNotExist(statErr) {
						t.Fatalf("failed packaging produced %s: %v", name, statErr)
					}
				}
				return
			}
			if runErr != nil {
				t.Fatalf("packaging failed: %v\n%s", runErr, output)
			}
			for name, want := range map[string]string{"schema-target.txt": test.output, "compatibility.json": string(compatibility)} {
				got, artifactErr := os.ReadFile(filepath.Join(root, "release", "dist", name))
				if artifactErr != nil || string(got) != want {
					t.Fatalf("%s = %q, error %v; want %q", name, got, artifactErr, want)
				}
			}
		})
	}
}

func TestParse_FullConfig(t *testing.T) {
	yaml := strings.Join([]string{
		"version: 1",
		"pipeline:",
		"  name: backend-ci",
		"  image: golang:1.24",
		"  application_version:",
		"    template: 0.4.{build_number}",
		"env:",
		"  KEY: value",
		"steps:",
		"  - name: Lint",
		"    run: golangci-lint run",
		"    timeout_seconds: 300",
		"    working_dir: backend",
		"    env:",
		"      FOO: bar",
		"  - name: Test",
		"    run: go test ./...",
		"artifacts:",
		"  - path: dist/**",
		"    version:",
		"      template: 1.2.{build_number}",
		"      channel: latest",
		"  - reports/*.xml",
	}, "\n")
	pf, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if pf.Pipeline.Name != "backend-ci" {
		t.Errorf("expected pipeline name backend-ci, got %q", pf.Pipeline.Name)
	}
	if pf.Pipeline.Image != "golang:1.24" {
		t.Errorf("expected pipeline image golang:1.24, got %q", pf.Pipeline.Image)
	}
	if pf.Pipeline.ApplicationVersion == nil || pf.Pipeline.ApplicationVersion.Template != "0.4.{build_number}" {
		t.Fatalf("application version=%#v, want template", pf.Pipeline.ApplicationVersion)
	}
	if pf.Artifacts.Declarations[0].Version == nil {
		t.Fatalf("expected first artifact declaration version config")
	}
	if pf.Artifacts.Declarations[0].Version.Template != "1.2.{build_number}" {
		t.Errorf("expected artifact version template 1.2.{build_number}, got %q", pf.Artifacts.Declarations[0].Version.Template)
	}
	if pf.Artifacts.Declarations[0].Version.Channel != "latest" {
		t.Errorf("expected artifact version channel latest, got %q", pf.Artifacts.Declarations[0].Version.Channel)
	}
	if pf.Env["KEY"] != "value" {
		t.Errorf("expected top-level env KEY=value")
	}
	if len(pf.Steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(pf.Steps))
	}
	if pf.Steps[0].WorkingDir != "backend" {
		t.Errorf("expected working_dir backend, got %q", pf.Steps[0].WorkingDir)
	}
	if pf.Steps[0].TimeoutSeconds == nil || *pf.Steps[0].TimeoutSeconds != 300 {
		t.Errorf("expected timeout_seconds 300")
	}
	if pf.Steps[0].Env["FOO"] != "bar" {
		t.Errorf("expected step env FOO=bar")
	}
	if pf.Steps[1].TimeoutSeconds != nil {
		t.Errorf("expected nil timeout_seconds for step 2")
	}
	if len(pf.Artifacts.Paths) != 2 {
		t.Fatalf("expected 2 artifact paths, got %d", len(pf.Artifacts.Paths))
	}
	if pf.Artifacts.Paths[0] != "dist/**" {
		t.Errorf("expected first artifact path dist/**, got %q", pf.Artifacts.Paths[0])
	}
}

func TestParse_CommandAliasForRun(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: run
    command: ./scripts/run.sh
`
	pf, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(pf.Steps) != 1 {
		t.Fatalf("expected 1 step, got %d", len(pf.Steps))
	}
	if pf.Steps[0].Run != "./scripts/run.sh" {
		t.Fatalf("expected run to be aliased from command, got %q", pf.Steps[0].Run)
	}
}

func TestParse_DependsOnPreservesOmittedAndExplicitEmpty(t *testing.T) {
	pf, err := ParseAndValidate([]byte(`
version: 1
steps:
  - name: omitted
    run: true
  - name: explicit root
    depends_on: []
    run: true
`))
	if err != nil {
		t.Fatalf("parse and validate: %v", err)
	}
	if pf.Steps[0].DependsOn != nil {
		t.Fatalf("omitted depends_on=%#v, want nil", pf.Steps[0].DependsOn)
	}
	if pf.Steps[1].DependsOn == nil || len(*pf.Steps[1].DependsOn) != 0 {
		t.Fatalf("explicit empty depends_on=%#v, want non-nil empty list", pf.Steps[1].DependsOn)
	}
}

func TestResolve_ExplicitDependenciesOverrideFrontier(t *testing.T) {
	resolved, err := LoadAndResolve([]byte(`
version: 1
steps:
  - name: First
    depends_on: []
    run: true
  - group:
      name: bootstrap
      steps:
        - name: Backend Dependencies
          depends_on: []
          run: true
        - name: Frontend Install
          depends_on: []
          run: true
  - group:
      name: verify
      steps:
        - name: Backend Vet
          depends_on: [backend dependencies]
          run: true
        - name: Frontend Test
          depends_on: [Frontend Install]
          run: true
  - name: Downstream
    run: true
`))
	if err != nil {
		t.Fatalf("load and resolve: %v", err)
	}
	assertResolvedDependencies(t, resolved, "First", nil)
	assertResolvedDependencies(t, resolved, "Backend Vet", []string{"node-001"})
	assertResolvedDependencies(t, resolved, "Frontend Test", []string{"node-002"})
	assertResolvedDependencies(t, resolved, "Downstream", []string{"node-003", "node-004"})
}

func TestResolve_ExplicitDependenciesAllowForwardReferences(t *testing.T) {
	resolved, err := LoadAndResolve([]byte(`
version: 1
steps:
  - name: consumer
    depends_on: [producer]
    run: true
  - name: producer
    depends_on: []
    run: true
`))
	if err != nil {
		t.Fatalf("load and resolve: %v", err)
	}
	assertResolvedDependencies(t, resolved, "consumer", []string{"node-001"})
	assertResolvedDependencies(t, resolved, "producer", nil)
}

func assertResolvedDependencies(t *testing.T, resolved *ResolvedPipeline, name string, want []string) {
	t.Helper()
	for _, step := range resolved.Steps {
		if step.Name == name {
			if strings.Join(step.DependsOnNodeIDs, ",") != strings.Join(want, ",") {
				t.Fatalf("step %q dependencies=%#v, want %#v", name, step.DependsOnNodeIDs, want)
			}
			return
		}
	}
	t.Fatalf("step %q not found", name)
}

func TestParse_UnknownField(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Lint
    run: golangci-lint run
    bogus_field: true
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected parse error for unknown field")
	}
	if _, ok := err.(*ParseError); !ok {
		t.Errorf("expected *ParseError, got %T", err)
	}
}

func TestParse_RejectsLegacyTopLevelReleaseField(t *testing.T) {
	yaml := `
version: 1
release:
  template: 1.2.{build_number}
steps:
  - name: Lint
    run: golangci-lint run
`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected parse error for legacy top-level release field")
	}
	if _, ok := err.(*ParseError); !ok {
		t.Fatalf("expected *ParseError, got %T", err)
	}
}

func TestParse_InvalidYAML(t *testing.T) {
	yaml := `{{{not valid yaml`
	_, err := Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected parse error for invalid YAML")
	}
}

func TestParseAndValidate_Valid(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Build
    run: make build
`
	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pf.Version != 1 {
		t.Errorf("expected version 1, got %d", pf.Version)
	}
}

func TestParseAndValidate_BadVersion(t *testing.T) {
	yaml := `
version: 2
steps:
  - name: Build
    run: make build
`
	_, err := ParseAndValidate([]byte(yaml))
	if err == nil {
		t.Fatal("expected validation error for version 2")
	}
}

func TestResolve_EnvMerge(t *testing.T) {
	yaml := `
version: 1
env:
  GLOBAL: one
  SHARED: from-pipeline
steps:
  - name: Step1
    run: echo hello
    env:
      SHARED: from-step
      LOCAL: step-only
  - name: Step2
    run: echo world
`
	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	rp := Resolve(pf)

	if rp.Steps[0].Env["GLOBAL"] != "one" {
		t.Errorf("step1 should inherit GLOBAL=one")
	}
	if rp.Steps[0].Env["SHARED"] != "from-step" {
		t.Errorf("step1 SHARED should be overridden to from-step, got %q", rp.Steps[0].Env["SHARED"])
	}
	if rp.Steps[0].Env["LOCAL"] != "step-only" {
		t.Errorf("step1 should have LOCAL=step-only")
	}
	if rp.Steps[1].Env["GLOBAL"] != "one" {
		t.Errorf("step2 should inherit GLOBAL=one")
	}
	if rp.Steps[1].Env["SHARED"] != "from-pipeline" {
		t.Errorf("step2 SHARED should remain from-pipeline, got %q", rp.Steps[1].Env["SHARED"])
	}
	if _, ok := rp.Steps[1].Env["LOCAL"]; ok {
		t.Errorf("step2 should not have LOCAL")
	}
}

func TestResolve_PipelineName(t *testing.T) {
	yaml := `
version: 1
pipeline:
  name: my-pipeline
steps:
  - name: Build
    run: make
`
	pf, _ := ParseAndValidate([]byte(yaml))
	rp := Resolve(pf)
	if rp.Name != "my-pipeline" {
		t.Errorf("expected pipeline name my-pipeline, got %q", rp.Name)
	}
}

func TestResolve_PipelineImage(t *testing.T) {
	yaml := `
version: 1
pipeline:
  name: my-pipeline
  image: golang:1.24
steps:
  - name: Build
    run: make
`
	pf, _ := ParseAndValidate([]byte(yaml))
	rp := Resolve(pf)
	if rp.Image != "golang:1.24" {
		t.Errorf("expected pipeline image golang:1.24, got %q", rp.Image)
	}
}

func TestResolve_PipelineImage_Optional(t *testing.T) {
	yaml := `
version: 1
pipeline:
  name: my-pipeline
steps:
  - name: Build
    run: make
`
	pf, _ := ParseAndValidate([]byte(yaml))
	rp := Resolve(pf)
	if rp.Image != "" {
		t.Errorf("expected empty pipeline image when not configured, got %q", rp.Image)
	}
}

func TestResolve_TimeoutSeconds(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: WithTimeout
    run: sleep 10
    timeout_seconds: 60
  - name: NoTimeout
    run: echo fast
`
	pf, _ := ParseAndValidate([]byte(yaml))
	rp := Resolve(pf)
	if rp.Steps[0].TimeoutSeconds != 60 {
		t.Errorf("expected timeout 60, got %d", rp.Steps[0].TimeoutSeconds)
	}
	if rp.Steps[1].TimeoutSeconds != 0 {
		t.Errorf("expected timeout 0, got %d", rp.Steps[1].TimeoutSeconds)
	}
}

func TestLoadAndResolve_FullRoundTrip(t *testing.T) {
	yaml := `
version: 1
pipeline:
  name: backend-ci
env:
  CI: "true"
steps:
  - name: Lint
    run: golangci-lint run
    working_dir: backend
    timeout_seconds: 300
    env:
      LINT_STRICT: "1"
  - name: Test
    run: go test ./...
    env:
      CI: "true"
`
	rp, err := LoadAndResolve([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rp.Name != "backend-ci" {
		t.Errorf("name: got %q", rp.Name)
	}
	if len(rp.Steps) != 2 {
		t.Fatalf("steps: expected 2, got %d", len(rp.Steps))
	}
	if rp.Steps[0].WorkingDir != "backend" {
		t.Errorf("step0 working_dir: got %q", rp.Steps[0].WorkingDir)
	}
	if rp.Steps[0].Env["CI"] != "true" {
		t.Errorf("step0 should inherit CI=true from pipeline env")
	}
	if rp.Steps[0].Env["LINT_STRICT"] != "1" {
		t.Errorf("step0 should have LINT_STRICT=1")
	}
}

func TestResolve_Artifacts(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Build
    run: make build
artifacts:
  - dist/**
  - reports/*.xml
`

	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rp := Resolve(pf)
	if len(rp.Artifacts.Paths) != 2 {
		t.Fatalf("expected 2 resolved artifact paths, got %d", len(rp.Artifacts.Paths))
	}
	if rp.Artifacts.Paths[0] != "dist/**" || rp.Artifacts.Paths[1] != "reports/*.xml" {
		t.Fatalf("unexpected artifact paths: %#v", rp.Artifacts.Paths)
	}
}

func TestParse_Artifacts_ObjectForm(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Build
    run: make build
artifacts:
  - path: pipeline.txt
  - path: success.doc
`

	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected parse/validate error: %v", err)
	}

	if len(pf.Artifacts.Paths) != 2 {
		t.Fatalf("expected 2 artifact paths, got %d", len(pf.Artifacts.Paths))
	}
	if pf.Artifacts.Paths[0] != "pipeline.txt" || pf.Artifacts.Paths[1] != "success.doc" {
		t.Fatalf("unexpected artifact paths: %#v", pf.Artifacts.Paths)
	}
}

func TestParse_ArtifactVersionApplicationVersionOptOut(t *testing.T) {
	pf, err := ParseAndValidate([]byte(`
version: 1
steps:
  - name: build
    run: make
artifacts:
  - path: dist/app.tgz
    version:
      inherit_application_version: false
`))
	if err != nil {
		t.Fatalf("parse and validate opt-out declaration: %v", err)
	}
	version := pf.Artifacts.Declarations[0].Version
	if version == nil || version.InheritApplicationVersion == nil || *version.InheritApplicationVersion {
		t.Fatalf("opt-out declaration=%#v, want explicit false", version)
	}
}

func TestResolve_CachePipelineDefaultAndStepOverride(t *testing.T) {
	yaml := "version: 1\n" +
		"pipeline:\n" +
		"  cache:\n" +
		"    preset: go\n" +
		"    policy: pull-push\n" +
		"steps:\n" +
		"  - name: test\n" +
		"    run: go test ./...\n" +
		"  - name: lint\n" +
		"    run: golangci-lint run\n" +
		"    cache:\n" +
		"      preset: node\n" +
		"      policy: pull\n"

	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	rp := Resolve(pf)

	if rp.Cache == nil {
		t.Fatal("expected pipeline cache to be resolved")
	}
	if len(rp.Steps) != 2 {
		t.Fatalf("expected two steps, got %d", len(rp.Steps))
	}

	if rp.Steps[0].Cache == nil {
		t.Fatal("expected step 0 to inherit pipeline cache")
	}
	if rp.Steps[0].Cache.Preset != "go" {
		t.Fatalf("expected step 0 preset go, got %#v", rp.Steps[0].Cache.Preset)
	}

	if rp.Steps[1].Cache == nil {
		t.Fatal("expected step 1 cache override to resolve")
	}
	if rp.Steps[1].Cache.Preset != "node" {
		t.Fatalf("expected step 1 preset node, got %#v", rp.Steps[1].Cache.Preset)
	}
	if rp.Steps[1].Cache.Policy != "pull" {
		t.Fatalf("expected step 1 policy pull, got %#v", rp.Steps[1].Cache.Policy)
	}
}

func TestResolve_CachePresetAndDefaultPolicy(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: test-job
    run: go test ./...
    cache:
      preset: python-uv
`

	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rp := Resolve(pf)

	if rp.Steps[0].Cache == nil {
		t.Fatal("expected cache to resolve")
	}
	if rp.Steps[0].Cache.Preset != "python-uv" {
		t.Fatalf("expected python-uv preset, got %#v", rp.Steps[0].Cache.Preset)
	}
	if rp.Steps[0].Cache.Policy != "pull-push" {
		t.Fatalf("expected default policy pull-push, got %#v", rp.Steps[0].Cache.Policy)
	}
}

func TestResolve_CacheComponentPolicyOverridesAreFullyResolved(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Backend Dependencies
    run: go mod download
    cache:
      preset: go
      policy: pull
      components:
        go-module: pull-push
  - name: Backend Test
    run: go test ./...
    cache:
      preset: go
      policy: pull
      components:
        go-build: pull-push
`
	pipeline, err := LoadAndResolve([]byte(yaml))
	if err != nil {
		t.Fatalf("load and resolve pipeline: %v", err)
	}

	dependencies := pipeline.Steps[0].Cache
	if dependencies == nil {
		t.Fatal("expected dependencies cache")
	}
	if dependencies.ComponentPolicies["go-module"] != domain.CachePolicyPullPush || dependencies.ComponentPolicies["go-build"] != domain.CachePolicyPull {
		t.Fatalf("dependencies component policies=%#v", dependencies.ComponentPolicies)
	}

	testStep := pipeline.Steps[1].Cache
	if testStep == nil {
		t.Fatal("expected test cache")
	}
	if testStep.ComponentPolicies["go-module"] != domain.CachePolicyPull || testStep.ComponentPolicies["go-build"] != domain.CachePolicyPullPush {
		t.Fatalf("test component policies=%#v", testStep.ComponentPolicies)
	}
}

func TestParseAndValidate_Artifacts_SimpleListEndToEnd(t *testing.T) {
	yaml := `
version: 1
pipeline:
  name: my-pipeline
steps:
  - name: greet
    run: echo "Hello from pipeline" > pipeline.txt
  - name: build
    run: echo "Hell yeah" > success.doc
artifacts:
  - pipeline.txt
  - success.doc
`

	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected parse/validate error: %v", err)
	}

	if len(pf.Artifacts.Paths) != 2 {
		t.Fatalf("expected 2 artifact paths, got %d", len(pf.Artifacts.Paths))
	}
	if pf.Artifacts.Paths[0] != "pipeline.txt" || pf.Artifacts.Paths[1] != "success.doc" {
		t.Fatalf("unexpected artifact paths: %#v", pf.Artifacts.Paths)
	}
}

func TestResolve_StepLevelArtifacts(t *testing.T) {
	yaml := `
version: 1
steps:
  - name: Build
    run: make build
    artifacts:
      - dist/**
      - build/output.tar.gz
  - name: Test
    run: go test ./...
artifacts:
  - reports/*.xml
`
	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rp := Resolve(pf)

	if len(rp.Steps[0].ArtifactPaths) != 2 {
		t.Fatalf("expected 2 step-level artifact paths on step 0, got %d", len(rp.Steps[0].ArtifactPaths))
	}
	if rp.Steps[0].ArtifactPaths[0] != "dist/**" {
		t.Fatalf("expected dist/**, got %q", rp.Steps[0].ArtifactPaths[0])
	}

	if len(rp.Steps[1].ArtifactPaths) != 0 {
		t.Fatalf("expected 0 step-level artifact paths on step 1, got %d", len(rp.Steps[1].ArtifactPaths))
	}

	if len(rp.Artifacts.Paths) != 1 {
		t.Fatalf("expected 1 pipeline-level artifact path, got %d", len(rp.Artifacts.Paths))
	}
	if rp.Artifacts.Paths[0] != "reports/*.xml" {
		t.Fatalf("expected reports/*.xml, got %q", rp.Artifacts.Paths[0])
	}
}

func TestParseAndResolve_TypedArtifactDeclarations(t *testing.T) {
	yaml := strings.Join([]string{
		"version: 1",
		"steps:",
		"  - name: Build image",
		"    run: docker build -t app .",
		"    artifacts:",
		"      - path: images/backend-image.tar",
		"        name: coyote-ci/backend",
		"        type: docker_image",
		"      - path: reports/junit.xml",
		"        type: generic",
		"        version:",
		"          template: 3.1.{build_number}",
		"          channel: latest",
		"artifacts:",
		"  - path: releases/summary.txt",
		"    type: generic",
	}, "\n")

	pf, err := ParseAndValidate([]byte(yaml))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(pf.Steps[0].Artifacts.Declarations) != 2 {
		t.Fatalf("expected 2 typed declarations, got %d", len(pf.Steps[0].Artifacts.Declarations))
	}
	if pf.Steps[0].Artifacts.Declarations[0].Type != domain.ArtifactTypeDockerImage {
		t.Fatalf("expected docker_image declaration, got %q", pf.Steps[0].Artifacts.Declarations[0].Type)
	}
	if pf.Steps[0].Artifacts.Declarations[0].Name != "coyote-ci/backend" {
		t.Fatalf("expected named declaration, got %q", pf.Steps[0].Artifacts.Declarations[0].Name)
	}
	if pf.Steps[0].Artifacts.Declarations[1].Version == nil {
		t.Fatal("expected step artifact version declaration")
	}
	if pf.Steps[0].Artifacts.Declarations[1].Version.Template != "3.1.{build_number}" {
		t.Fatalf("expected generated version template, got %#v", pf.Steps[0].Artifacts.Declarations[1].Version)
	}
	if pf.Steps[0].Artifacts.Declarations[1].Version.Channel != "latest" {
		t.Fatalf("expected generated version channel latest, got %#v", pf.Steps[0].Artifacts.Declarations[1].Version)
	}

	rp := Resolve(pf)
	if len(rp.Steps[0].ArtifactDecls) != 2 {
		t.Fatalf("expected 2 resolved artifact declarations, got %d", len(rp.Steps[0].ArtifactDecls))
	}
	if rp.Steps[0].ArtifactDecls[0].Type != domain.ArtifactTypeDockerImage {
		t.Fatalf("expected resolved docker_image declaration, got %q", rp.Steps[0].ArtifactDecls[0].Type)
	}
	if rp.Steps[0].ArtifactDecls[0].Name != "coyote-ci/backend" {
		t.Fatalf("expected resolved artifact name, got %q", rp.Steps[0].ArtifactDecls[0].Name)
	}
	if rp.Steps[0].ArtifactDecls[1].Version == nil || rp.Steps[0].ArtifactDecls[1].Version.Template != "3.1.{build_number}" {
		t.Fatalf("expected resolved artifact version template, got %#v", rp.Steps[0].ArtifactDecls[1].Version)
	}
	if len(rp.Artifacts.Declarations) != 1 || rp.Artifacts.Declarations[0].Type != domain.ArtifactTypeGeneric {
		t.Fatalf("expected one generic pipeline-level declaration, got %#v", rp.Artifacts.Declarations)
	}
}
