package qa

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func coverageGateScript(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve the test file location")
	}
	path := filepath.Join(filepath.Dir(thisFile), "..", "..", "scripts", "coverage-gate.sh")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("coverage gate script not found at %s: %v", path, err)
	}
	return path
}

// coverRepo is a throwaway Go module with a git history, used so the gate can
// run `git diff` and `go test -coverprofile` for real. Synthetic profiles are
// not viable: `go tool cover -func` reads the source files to count statements.
type coverRepo struct {
	dir string
	t   *testing.T
}

func newCoverRepo(t *testing.T) *coverRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	repo := &coverRepo{dir: t.TempDir(), t: t}
	repo.write("go.mod", "module cover/fixture\n\ngo 1.25\n")

	// One covered function and one uncovered function: a known, stable ratio.
	repo.write("thing.go", `package thing

func Covered(value int) int {
	if value > 0 {
		return value * 2
	}
	return 0
}

func Uncovered(value int) int {
	if value > 100 {
		return value - 1
	}
	if value > 50 {
		return value + 1
	}
	return value
}
`)
	repo.write("thing_test.go", `package thing

import "testing"

func TestCovered(t *testing.T) {
	if Covered(2) != 4 {
		t.Fatal("bad")
	}
	if Covered(-1) != 0 {
		t.Fatal("bad")
	}
}
`)
	repo.git("init", "-q")
	repo.git("config", "user.email", "cover@test.local")
	repo.git("config", "user.name", "cover")
	repo.git("add", "-A")
	repo.git("commit", "-q", "-m", "chore: baseline")
	return repo
}

func (r *coverRepo) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatalf("write %s: %v", name, err)
	}
}

func (r *coverRepo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r *coverRepo) baseline(totalBaseline, diffMin string) {
	r.t.Helper()
	r.write(".phanes/quality-baseline.env",
		"COVERAGE_TOTAL_BASELINE="+totalBaseline+"\nDIFF_COVERAGE_MIN="+diffMin+"\n")
}

func (r *coverRepo) runGate(base string) (string, int) {
	r.t.Helper()
	cmd := exec.Command("sh", coverageGateScript(r.t), base)
	cmd.Dir = r.dir
	// HOME is deliberately NOT overridden: GOCACHE lives under it, and pointing
	// it at an empty temp dir forces Go to rebuild the standard library for
	// every case (measured ~10s per test instead of ~1s).
	cmd.Env = os.Environ()

	out, err := cmd.CombinedOutput()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		r.t.Fatalf("run coverage gate: %v\n%s", err, out)
	}
	return string(out), code
}

// The total ratchet must block a drop and allow a hold or a rise.
func TestCoverageRatchetDirection(t *testing.T) {
	tests := []struct {
		name          string
		totalBaseline string
		wantExit      int
		wantText      string
	}{
		{
			name:          "coverage below the baseline blocks",
			totalBaseline: "99.0",
			wantExit:      1,
			wantText:      "only turns one way",
		},
		{
			name:          "coverage above the baseline passes and asks to raise it",
			totalBaseline: "10.0",
			wantExit:      0,
			wantText:      "Raise COVERAGE_TOTAL_BASELINE",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := newCoverRepo(t)
			repo.baseline(tc.totalBaseline, "0")

			out, code := repo.runGate("HEAD")
			if code != tc.wantExit {
				t.Errorf("exit = %d, want %d\noutput:\n%s", code, tc.wantExit, out)
			}
			if !strings.Contains(out, tc.wantText) {
				t.Errorf("output does not mention %q\noutput:\n%s", tc.wantText, out)
			}
		})
	}
}

// This is the gate's whole purpose: new production code with no tests must
// block. The mutation gate structurally cannot catch this, because uncovered
// mutants are skipped rather than run.
func TestDiffCoverageBlocksUntestedNewCode(t *testing.T) {
	repo := newCoverRepo(t)
	repo.baseline("0", "80")
	repo.write("untested.go", `package thing

func BrandNew(value int) string {
	if value > 10 {
		return "high"
	}
	if value > 5 {
		return "medium"
	}
	if value > 0 {
		return "low"
	}
	return "zero"
}
`)
	repo.git("add", "-A")

	out, code := repo.runGate("HEAD")
	if code != 1 {
		t.Fatalf("untested new code passed the coverage gate (exit %d)\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "untested.go") {
		t.Errorf("the failure does not name the untested file\noutput:\n%s", out)
	}
}

// bigCoveredFile returns a fully covered addition of n statements, plus the
// test that covers it. Extracted so the calling test stays under the project's
// max_function_lines threshold.
func bigCoveredFile(statements int) (source, test string) {
	source = "package thing\n\nfunc Big(value int) int {\n"
	for i := 0; i < statements; i++ {
		source += "\tvalue++\n"
	}
	source += "\treturn value\n}\n"

	test = "package thing\n\nimport \"testing\"\n\nfunc TestBig(t *testing.T) {\n\tif Big(0) != " +
		itoa(statements) + " {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n"
	return source, test
}

func itoa(value int) string {
	return strconv.Itoa(value)
}

// sneakyUntestedFile is a small addition with no test at all: exactly what the
// aggregate diff percentage would hide inside a large tested change.
const sneakyUntestedFile = `package thing

func Sneaky(value int) string {
	if value > 3 {
		return "a"
	}
	if value > 2 {
		return "b"
	}
	if value > 1 {
		return "c"
	}
	if value > 0 {
		return "d"
	}
	return "e"
}
`

// The aggregate diff percentage dilutes: verified on the real repository, an
// untested 8-statement function inside a 178-statement diff still scored 92.1%.
// The per-file check is what closes that hole.
//
// The fixture is calibrated so the AGGREGATE PASSES (well above 80%) while one
// file sits at 0%. An earlier version used only 30 covered statements, making
// the aggregate 77.5% — it failed for the wrong reason, and a mutant that
// deleted the per-file check survived.
func TestDiffCoveragePerFileCatchesWhatAggregateDilutes(t *testing.T) {
	repo := newCoverRepo(t)
	repo.baseline("0", "80")

	source, test := bigCoveredFile(120)
	repo.write("big.go", source)
	repo.write("big_test.go", test)
	repo.write("sneaky.go", sneakyUntestedFile)
	repo.git("add", "-A")

	out, code := repo.runGate("HEAD")
	if code != 1 {
		t.Fatalf("a diluted untested file slipped through (exit %d)\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "sneaky.go") {
		t.Errorf("the per-file check did not name sneaky.go\noutput:\n%s", out)
	}
	// Prove the aggregate really did pass, so this test can only be satisfied
	// by the per-file check.
	if !strings.Contains(out, "FAILED per file") {
		t.Errorf("the failure did not come from the per-file check\noutput:\n%s", out)
	}
}

// Reformatting must not demand new tests. Verified against the real repository:
// without -w, `gofmt -w .` on internal/mcp/setup.go reported 3/9 covered and
// failed the gate.
//
// The rewrite below must be a REAL whitespace change. An earlier version
// rewrote the file byte-identically, producing no diff at all, so the test
// passed trivially and a mutant that removed -w survived.
func TestDiffCoverageIgnoresWhitespaceOnlyChanges(t *testing.T) {
	repo := newCoverRepo(t)
	repo.baseline("0", "80")

	// Same statements, different indentation and spacing, inside the UNCOVERED
	// function. Without -w these lines register as changed and uncovered.
	repo.write("thing.go", `package thing

func Covered(value int) int {
	if value > 0 {
		return value * 2
	}
	return 0
}

func Uncovered(value int) int {
        if value  >  100 {
                return value  -  1
        }
        if value  >  50 {
                return value  +  1
        }
        return value
}
`)
	repo.git("add", "-A")

	// Sanity check: without -w git must see these lines as changed, otherwise
	// the test would prove nothing.
	raw := exec.Command("git", "diff", "-U0", "HEAD", "--", "thing.go")
	raw.Dir = repo.dir
	rawOut, err := raw.CombinedOutput()
	if err != nil {
		t.Fatalf("git diff: %v\n%s", err, rawOut)
	}
	if !strings.Contains(string(rawOut), "@@") {
		t.Fatal("fixture produced no diff at all; the whitespace rewrite is a no-op")
	}

	out, code := repo.runGate("HEAD")
	if code != 0 {
		t.Errorf("a whitespace-only change was asked to add tests (exit %d)\noutput:\n%s", code, out)
	}
}

// A small edit inside an uncovered region must not read as 0% and block: on a
// one-line change that number carries no information.
func TestDiffCoverageIgnoresTinyChangesBelowThreshold(t *testing.T) {
	repo := newCoverRepo(t)
	repo.baseline("0", "80")
	repo.write("tiny.go", "package thing\n\nfunc Tiny() int {\n\treturn 1\n}\n")
	repo.git("add", "-A")

	out, code := repo.runGate("HEAD")
	if code != 0 {
		t.Errorf("a change below the per-file statement floor blocked the gate (exit %d)\noutput:\n%s", code, out)
	}
}

func TestCoverageGateSkipsWhenRepoIsNotGo(t *testing.T) {
	repo := newCoverRepo(t)
	repo.baseline("99.0", "99")
	if err := os.Remove(filepath.Join(repo.dir, "go.mod")); err != nil {
		t.Fatalf("remove go.mod: %v", err)
	}

	out, code := repo.runGate("HEAD")
	if code != 0 {
		t.Errorf("coverage gate failed in a non-Go repository (exit %d)\noutput:\n%s", code, out)
	}
	if !strings.Contains(out, "no go.mod") {
		t.Errorf("skip reason was not explained\noutput:\n%s", out)
	}
}
