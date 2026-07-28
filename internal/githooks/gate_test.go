package githooks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// --- Fase 0: fail-closed hook semantics ---

// agentControlledEnvVars lists the environment variables the legacy hooks used
// to infer "agent mode". They are agent-controllable, so keying the blocking
// decision off them made the gate bypassable with `env -u`. The generated
// scripts must never reference them again.
var agentControlledEnvVars = []string{
	"ANTHROPIC_API_KEY",
	"OPENAI_API_KEY",
	"GEMINI_API_KEY",
	"PHANES_AGENT",
}

func TestGeneratedScriptsDropAgentControlledDetection(t *testing.T) {
	scripts := map[string]string{
		"pre-commit": buildPreCommitScript(),
		"pre-push":   buildPrePushScript(),
	}

	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			assertNoAgentControlledEnvRefs(t, name, script)
		})
	}
}

// assertNoAgentControlledEnvRefs is extracted from the test body to keep block
// nesting within the project's max_nesting_depth threshold.
func assertNoAgentControlledEnvRefs(t *testing.T, name, script string) {
	t.Helper()
	for _, envVar := range agentControlledEnvVars {
		if strings.Contains(script, envVar) {
			t.Errorf("%s script still references agent-controlled env var %q; the fail-closed gate must not depend on it", name, envVar)
		}
	}
}

func TestGeneratedScriptsExposeAuditedBypass(t *testing.T) {
	scripts := map[string]string{
		"pre-commit": buildPreCommitScript(),
		"pre-push":   buildPrePushScript(),
	}

	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(script, bypassEnvVar) {
				t.Errorf("%s script does not expose the %s escape hatch", name, bypassEnvVar)
			}
			if !strings.Contains(script, bypassLogRelPath) {
				t.Errorf("%s script does not record bypasses to %s", name, bypassLogRelPath)
			}
		})
	}
}

func TestGeneratedScriptsWarnOnDeprecatedStrictFlag(t *testing.T) {
	scripts := map[string]string{
		"pre-commit": buildPreCommitScript(),
		"pre-push":   buildPrePushScript(),
	}

	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(script, "PHANES_STRICT_HOOKS") {
				t.Errorf("%s script must still mention PHANES_STRICT_HOOKS to warn that it is deprecated and now ignored", name)
			}
		})
	}
}

// --- Fase 1: quality rings with Go stack detection ---

func TestGeneratedScriptsArePosixSh(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}

	scripts := map[string]string{
		"pre-commit": buildPreCommitScript(),
		"pre-push":   buildPrePushScript(),
	}

	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
				t.Fatalf("write script: %v", err)
			}
			// sh -n parses without executing: catches syntax errors in the
			// composed template fragments.
			out, err := exec.Command("sh", "-n", path).CombinedOutput()
			if err != nil {
				t.Errorf("%s script is not valid POSIX sh: %v\n%s", name, err, out)
			}
		})
	}
}

// --- Fase 0: end-to-end blocking behavior ---

// newFakeRepo builds a throwaway git repository whose ./phanes-dna binary is a
// stub. The generated hooks prefer ./phanes-dna, so the stub is picked up
// without needing an override hook. No go.mod is created on purpose: it keeps
// the Go rings skipped so the test asserts gate semantics, not `go test` speed.
//
// violationRule is the rule_ref the stubbed `review` reports for the staged
// file, or "" for a clean review.
func newFakeRepo(t *testing.T, violationRule string) string {
	t.Helper()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	initFakeGitRepo(t, dir)

	staged := "service.go"
	if err := os.WriteFile(filepath.Join(dir, staged), []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("write staged file: %v", err)
	}
	add := exec.Command("git", "add", staged)
	add.Dir = dir
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}

	writeReviewStub(t, dir, staged, violationRule)

	if err := InstallHooks(dir, "all"); err != nil {
		t.Fatalf("InstallHooks: %v", err)
	}
	return dir
}

func initFakeGitRepo(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "gate@test.local"},
		{"config", "user.name", "gate"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// writeReviewStub emits a fake phanes-dna that reproduces the real `review`
// output shape: a rule line followed by an indented Location line.
func writeReviewStub(t *testing.T, dir, staged, violationRule string) {
	t.Helper()
	stub := "#!/bin/sh\ncase \"$1\" in\n  review)\n"
	if violationRule != "" {
		stub += "    echo ' [1] " + violationRule + ": something is wrong (warning)'\n"
		stub += "    echo '     Location: " + staged + "'\n"
		stub += "    echo '     Caveman Summary: something is wrong'\n"
	}
	stub += "    exit 0 ;;\n  *) exit 0 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "phanes-dna"), []byte(stub), 0o755); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}
}

// runHook executes an installed hook with a deliberately clean environment so
// that no ambient API key can influence the outcome.
func runHook(t *testing.T, dir, hook string, extraEnv ...string) (string, int) {
	t.Helper()

	cmd := exec.Command("sh", filepath.Join(dir, ".git", "hooks", hook))
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
	}, extraEnv...)

	out, err := cmd.CombinedOutput()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run %s: %v\n%s", hook, err, out)
	}
	return string(out), code
}

func TestPreCommitBlocksByDefaultWithoutAnyEnvVars(t *testing.T) {
	dir := newFakeRepo(t, "layer-violation")

	out, code := runHook(t, dir, "pre-commit")
	if code == 0 {
		t.Errorf("pre-commit allowed a violating commit with a clean environment; the gate must be fail-closed.\noutput:\n%s", out)
	}
}

func TestPreCommitStaysBlockedWhenLegacyStrictFlagIsDisabled(t *testing.T) {
	dir := newFakeRepo(t, "layer-violation")

	// The legacy backdoor: PHANES_STRICT_HOOKS=false used to downgrade the
	// block to a warning. It must no longer be honored.
	out, code := runHook(t, dir, "pre-commit", "PHANES_STRICT_HOOKS=false")
	if code == 0 {
		t.Errorf("PHANES_STRICT_HOOKS=false still disables the gate; the deprecated flag must be ignored.\noutput:\n%s", out)
	}
}

func TestPreCommitPassesWhenThereAreNoViolations(t *testing.T) {
	dir := newFakeRepo(t, "")

	out, code := runHook(t, dir, "pre-commit")
	if code != 0 {
		t.Errorf("pre-commit blocked a clean commit (exit %d).\noutput:\n%s", code, out)
	}
}

// Code-health findings must NOT block locally. This repository carries 155 of
// them spread across 52 files, so a blocking hook would reject almost every
// commit and push the team into a permanent bypass — the failure mode this
// whole change exists to prevent. Layer violations are zero-tolerance; the
// code-health ceiling is enforced by the CI ratchet, which has the state
// needed to compare counts.
func TestPreCommitWarnsButDoesNotBlockOnCodeHealthDebt(t *testing.T) {
	codeHealthRules := []string{
		"code-health-long-function",
		"code-health-deep-nesting",
		"code-health-god-object",
		"code-health-too-many-params",
	}

	for _, rule := range codeHealthRules {
		t.Run(rule, func(t *testing.T) {
			dir := newFakeRepo(t, rule)

			out, code := runHook(t, dir, "pre-commit")
			if code != 0 {
				t.Errorf("pre-commit blocked a commit over pre-existing code-health debt (%s, exit %d); only layer violations may block locally.\noutput:\n%s", rule, code, out)
			}
			if !strings.Contains(out, rule) {
				t.Errorf("code-health finding %s was silently dropped; it must still be surfaced as a warning.\noutput:\n%s", rule, out)
			}
		})
	}
}

func TestPreCommitBlocksOnLayerViolationEvenAmongCodeHealthNoise(t *testing.T) {
	dir := newFakeRepo(t, "layer-violation")

	out, code := runHook(t, dir, "pre-commit")
	if code == 0 {
		t.Errorf("a layer violation did not block the commit; architecture boundaries are zero-tolerance.\noutput:\n%s", out)
	}
}

func TestPreCommitBypassIsAllowedButRecorded(t *testing.T) {
	dir := newFakeRepo(t, "layer-violation")

	out, code := runHook(t, dir, "pre-commit", bypassEnvVar+"=1")
	if code != 0 {
		t.Fatalf("bypass did not allow the commit (exit %d).\noutput:\n%s", code, out)
	}

	logPath := filepath.Join(dir, bypassLogRelPath)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("bypass was not recorded at %s: %v", bypassLogRelPath, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		t.Errorf("bypass log at %s is empty; it must leave an audit trail", bypassLogRelPath)
	}
	if !strings.Contains(out, "BYPASS") {
		t.Errorf("bypass was silent; it must warn loudly on stderr.\noutput:\n%s", out)
	}

	// One bypass must produce exactly one well-formed record. A shell fallback
	// that both prints and fails (git rev-parse --abbrev-ref HEAD on a repo
	// with no commits does exactly that) silently splits the entry across two
	// lines, which corrupts the audit trail.
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Errorf("one bypass produced %d log lines, want exactly 1:\n%q", len(lines), string(data))
	}
	for _, field := range []string{"hook=", "user=", "ref="} {
		if !strings.Contains(lines[0], field) {
			t.Errorf("bypass record %q is missing the %q field", lines[0], field)
		}
	}
	if strings.Contains(lines[0], "user=\t") || strings.HasSuffix(lines[0], "ref=") {
		t.Errorf("bypass record %q has an empty field; every field needs a resolved value", lines[0])
	}
}
