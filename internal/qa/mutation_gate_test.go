package qa

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// mutationGateScript resolves scripts/mutation-gate.sh from this test file's
// location, so the tests do not depend on the working directory.
func mutationGateScript(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve the test file location")
	}
	path := filepath.Join(filepath.Dir(thisFile), "..", "..", "scripts", "mutation-gate.sh")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mutation gate script not found at %s: %v", path, err)
	}
	return path
}

type fixtureMutation struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type fixtureFile struct {
	FileName  string            `json:"file_name"`
	Mutations []fixtureMutation `json:"mutations"`
}

type fixtureReport struct {
	GoModule string        `json:"go_module"`
	Files    []fixtureFile `json:"files"`
}

// newGateEnv builds an isolated repository-like directory containing a go.mod,
// a baseline file with the given threshold, and a fixture mutation report.
func newGateEnv(t *testing.T, threshold string, mutations []fixtureMutation) (dir, reportPath string) {
	t.Helper()

	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module qa/fixture\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	phanesDir := filepath.Join(dir, ".phanes")
	if err := os.MkdirAll(phanesDir, 0o755); err != nil {
		t.Fatalf("mkdir .phanes: %v", err)
	}
	baseline := "MUTATION_MIN_EFFICACY=" + threshold + "\n"
	if err := os.WriteFile(filepath.Join(phanesDir, "quality-baseline.env"), []byte(baseline), 0o644); err != nil {
		t.Fatalf("write baseline: %v", err)
	}

	report := fixtureReport{
		GoModule: "qa/fixture",
		Files:    []fixtureFile{{FileName: "internal/thing/thing.go", Mutations: mutations}},
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	reportPath = filepath.Join(phanesDir, "mutation-report.json")
	if err := os.WriteFile(reportPath, data, 0o644); err != nil {
		t.Fatalf("write fixture report: %v", err)
	}
	return dir, reportPath
}

// runGate executes the gate in evaluation-only mode against the fixture.
func runGate(t *testing.T, dir, reportPath string, extraEnv ...string) (string, int) {
	t.Helper()

	cmd := exec.Command("sh", mutationGateScript(t), "HEAD")
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"MUTATION_EVAL_ONLY=1",
		"MUTATION_REPORT=" + reportPath,
		// A stub on PATH is unnecessary in eval-only mode, but the script still
		// probes for the binary before deciding to skip.
		"GREMLINS_BIN=" + stubGremlins(t, dir),
	}, extraEnv...)

	out, err := cmd.CombinedOutput()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run gate: %v\n%s", err, out)
	}
	return string(out), code
}

func stubGremlins(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "gremlins-stub")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write gremlins stub: %v", err)
	}
	return path
}

func killed(n int) []fixtureMutation {
	out := make([]fixtureMutation, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fixtureMutation{Type: "CONDITIONALS_NEGATION", Status: "KILLED", Line: 10 + i})
	}
	return out
}

func lived(n int) []fixtureMutation {
	out := make([]fixtureMutation, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fixtureMutation{Type: "CONDITIONALS_BOUNDARY", Status: "LIVED", Line: 100 + i})
	}
	return out
}

// verdictCase describes one mutation-gate scenario.
type verdictCase struct {
	name      string
	threshold string
	mutations []fixtureMutation
	wantExit  int
	wantText  string
}

// verdictCases is extracted from the test body to stay under the project's
// max_function_lines threshold.
func verdictCases() []verdictCase {
	return []verdictCase{
		{
			name:      "all mutants killed passes",
			threshold: "80",
			mutations: killed(10),
			wantExit:  0,
			wantText:  "passed",
		},
		{
			// The real gremlins v0.6.0 threshold check fails when the score
			// EQUALS the threshold. This gate must not inherit that bug.
			name:      "score exactly at the threshold passes",
			threshold: "80",
			mutations: append(killed(8), lived(2)...),
			wantExit:  0,
			wantText:  "80.00%",
		},
		{
			name:      "score below the threshold blocks",
			threshold: "80",
			mutations: append(killed(7), lived(3)...),
			wantExit:  1,
			wantText:  "FAILED",
		},
		{
			// Docs-only or comment-only diffs produce no testable mutants.
			// Dividing by zero here would break every such change.
			name:      "no testable mutants passes instead of dividing by zero",
			threshold: "80",
			mutations: []fixtureMutation{},
			wantExit:  0,
			wantText:  "nothing to measure",
		},
		{
			// NOT COVERED mutants are skipped by the engine and can never
			// survive, so they must not count toward or against efficacy.
			name:      "not-covered mutants are reported but do not affect the verdict",
			threshold: "80",
			mutations: append(killed(10), fixtureMutation{Type: "CONDITIONALS_NEGATION", Status: "NOT COVERED", Line: 50}),
			wantExit:  0,
			wantText:  "NOT COVERED",
		},
	}
}

func TestMutationGateVerdict(t *testing.T) {
	for _, tc := range verdictCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir, report := newGateEnv(t, tc.threshold, tc.mutations)
			out, code := runGate(t, dir, report)

			if code != tc.wantExit {
				t.Errorf("exit = %d, want %d\noutput:\n%s", code, tc.wantExit, out)
			}
			if !strings.Contains(out, tc.wantText) {
				t.Errorf("output does not mention %q\noutput:\n%s", tc.wantText, out)
			}
		})
	}
}

// A failing gate must name every surviving mutant with file and line, otherwise
// the developer has no way to act on the result.
func TestMutationGateNamesSurvivingMutants(t *testing.T) {
	dir, report := newGateEnv(t, "90", append(killed(1), lived(2)...))

	out, code := runGate(t, dir, report)
	if code != 1 {
		t.Fatalf("expected the gate to block, got exit %d\noutput:\n%s", code, out)
	}
	for _, want := range []string{"internal/thing/thing.go:100", "internal/thing/thing.go:101", "CONDITIONALS_BOUNDARY"} {
		if !strings.Contains(out, want) {
			t.Errorf("failure output does not locate the surviving mutant %q\noutput:\n%s", want, out)
		}
	}
}

// Non-Go repositories must not fail the gate: the engine is Go-only for now.
func TestMutationGateSkipsWhenRepoIsNotGo(t *testing.T) {
	dir, report := newGateEnv(t, "80", append(killed(1), lived(9)...))
	if err := os.Remove(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("remove go.mod: %v", err)
	}

	out, code := runGate(t, dir, report)
	if code != 0 {
		t.Errorf("gate failed in a non-Go repository (exit %d); it must skip cleanly.\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "no go.mod") {
		t.Errorf("skip reason was not explained.\noutput:\n%s", out)
	}
}

// When gremlins is absent the gate must skip with instructions rather than
// blocking every commit on a machine that has not installed the tool.
func TestMutationGateSkipsWhenEngineMissing(t *testing.T) {
	dir, report := newGateEnv(t, "80", append(killed(1), lived(9)...))

	cmd := exec.Command("sh", mutationGateScript(t), "HEAD")
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + dir, // empty of gremlins
		"HOME=" + dir,
		"MUTATION_EVAL_ONLY=1",
		"MUTATION_REPORT=" + report,
		"GREMLINS_BIN=definitely-not-installed-gremlins",
	}

	out, err := cmd.CombinedOutput()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	}
	if code != 0 {
		t.Errorf("gate blocked because gremlins is not installed (exit %d); it must skip.\noutput:\n%s", code, out)
	}
	if !strings.Contains(string(out), "go install") {
		t.Errorf("skip message does not tell the user how to install the engine.\noutput:\n%s", out)
	}
}
