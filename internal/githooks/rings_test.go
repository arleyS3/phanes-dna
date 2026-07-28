package githooks

import (
	"strings"
	"testing"
)

// Ring composition tests: which quality rings land in which hook, and at what
// cost. Split out of gate_test.go to stay under the project's
// max_functions_per_file threshold.

func TestPreCommitRingsStayFastAndSkipRace(t *testing.T) {
	script := buildPreCommitScript()

	for _, want := range []string{"gofmt -l", "go vet ./...", "go build", "go test ./..."} {
		if !strings.Contains(script, want) {
			t.Errorf("pre-commit script is missing quality ring command %q", want)
		}
	}

	// -race costs 11.17s vs 2.91s measured on this repo: too slow for every
	// commit, so it belongs to pre-push only.
	if strings.Contains(script, "-race") {
		t.Error("pre-commit script must not run the race detector; it belongs in pre-push to keep commit latency low")
	}
}

func TestPrePushRunsRaceDetector(t *testing.T) {
	script := buildPrePushScript()

	if !strings.Contains(script, "go test -race") {
		t.Error("pre-push script must run the race detector over the full suite")
	}
	if !strings.Contains(script, "./...") {
		t.Error("pre-push script must run the race detector over every package")
	}
}

// Ring 5 belongs to pre-push only. Scoped to a diff it costs ~2s, but it needs
// a remote base to diff against and an extra binary, so pre-commit stays lean.
func TestMutationRingIsPrePushOnly(t *testing.T) {
	prePush := buildPrePushScript()
	preCommit := buildPreCommitScript()

	if !strings.Contains(prePush, "mutation-gate.sh") {
		t.Error("pre-push script must invoke the mutation gate (Ring 5)")
	}
	if strings.Contains(preCommit, "mutation-gate.sh") {
		t.Error("pre-commit must not run the mutation gate; it belongs in pre-push")
	}
}

// Ring 4 also belongs to pre-push: it needs a diff base, and measuring coverage
// over the whole module is too slow to pay on every commit.
func TestCoverageRingIsPrePushOnly(t *testing.T) {
	prePush := buildPrePushScript()
	preCommit := buildPreCommitScript()

	if !strings.Contains(prePush, "coverage-gate.sh") {
		t.Error("pre-push script must invoke the coverage gate (Ring 4)")
	}
	if strings.Contains(preCommit, "coverage-gate.sh") {
		t.Error("pre-commit must not run the coverage gate; it belongs in pre-push")
	}
}

// The suite must be executed once, not twice. pre-push already runs the full
// suite for Ring 2, so it writes a coverage profile there and the coverage gate
// reuses it via COVERAGE_EVAL_ONLY instead of re-running everything.
func TestPrePushMeasuresCoverageWithoutRerunningTheSuite(t *testing.T) {
	script := buildPrePushScript()

	if !strings.Contains(script, "-coverprofile=") {
		t.Error("the pre-push test ring must emit a coverage profile so Ring 4 can reuse it")
	}
	if !strings.Contains(script, "COVERAGE_EVAL_ONLY=1") {
		t.Error("the coverage gate must run in evaluation-only mode to avoid a second full test run")
	}
	if strings.Count(script, "if ! go test -race") != 1 {
		t.Errorf("the race suite must be INVOKED exactly once, found %d invocations",
			strings.Count(script, "if ! go test -race"))
	}
}

// The mutation ring must never block a push just because the script or the
// engine is absent — that would make the hook unusable on a fresh clone.
func TestMutationRingDegradesWhenScriptAbsent(t *testing.T) {
	script := buildPrePushScript()

	if !strings.Contains(script, "-f scripts/mutation-gate.sh") {
		t.Error("pre-push must probe for scripts/mutation-gate.sh before running it")
	}
}

func TestGeneratedScriptsDegradeWhenRepoIsNotGo(t *testing.T) {
	scripts := map[string]string{
		"pre-commit": buildPreCommitScript(),
		"pre-push":   buildPrePushScript(),
	}

	for name, script := range scripts {
		t.Run(name, func(t *testing.T) {
			// The Go rings are gated on a runtime go.mod probe so that the same
			// generated hook degrades cleanly in Java/TS/Python repositories
			// instead of failing with "go: command not found".
			if !strings.Contains(script, `-f go.mod`) {
				t.Errorf("%s script must probe for go.mod before running Go-only rings", name)
			}
		})
	}
}
