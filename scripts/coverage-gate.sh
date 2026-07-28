#!/bin/sh
# Phanes DNA — coverage gate (Ring 4).
#
# Two independent verdicts, deliberately separated:
#
#   1. TOTAL RATCHET. The repository-wide percentage may never drop below the
#      recorded baseline. This is not a "reach 80%" target — a global target
#      fails on day one against existing debt and ends up either disabled or
#      quietly lowered. The ratchet accepts today's number and forbids
#      regression.
#
#   2. DIFFERENTIAL COVERAGE. Lines ADDED or MODIFIED in this change must be
#      covered above a threshold. This is the gate that catches new code
#      shipped without tests, which the mutation gate structurally CANNOT do:
#      gremlins is coverage-guided, so mutants on untested lines are reported
#      NOT COVERED, never run, and can never survive. Ring 5 measures whether
#      existing tests are strong; Ring 4 measures whether tests exist at all.
#
# Usage:
#   scripts/coverage-gate.sh [base-ref]
#
# Exit codes:
#   0  both verdicts passed
#   1  a verdict failed
#   2  setup problem

set -e

BASE_REF="${1:-}"
BASELINE_FILE=".phanes/quality-baseline.env"
PROFILE="${COVERAGE_PROFILE:-.phanes/coverage.out}"

if ! command -v python3 >/dev/null 2>&1; then
  echo "❌ coverage gate: python3 is required." >&2
  exit 2
fi

if [ ! -f go.mod ]; then
  echo "ℹ️  coverage gate: no go.mod detected; skipping (Go-only engine)." >&2
  exit 0
fi

COVERAGE_TOTAL_BASELINE=0
DIFF_COVERAGE_MIN=0
if [ -f "$BASELINE_FILE" ]; then
  # shellcheck source=/dev/null  # data file, resolved at run time
  . "./$BASELINE_FILE"
fi

if [ -z "$BASE_REF" ]; then
  if git rev-parse --verify --quiet origin/main >/dev/null 2>&1; then
    BASE_REF="origin/main"
  elif git rev-parse --verify --quiet origin/master >/dev/null 2>&1; then
    BASE_REF="origin/master"
  else
    BASE_REF="HEAD"
  fi
fi

mkdir -p "$(dirname "$PROFILE")"

# COVERAGE_EVAL_ONLY=1 reuses an existing profile; used by the tests and by CI
# when an earlier step already produced it.
if [ "${COVERAGE_EVAL_ONLY:-0}" != "1" ]; then
  echo "📊 Phanes DNA: measuring coverage..."
  go test -count=1 -coverprofile="$PROFILE" -covermode=atomic ./... >/dev/null 2>&1 || {
    echo "❌ coverage gate: the test suite failed; fix the tests first." >&2
    exit 1
  }
fi

if [ ! -f "$PROFILE" ]; then
  echo "❌ coverage gate: no coverage profile at $PROFILE." >&2
  exit 2
fi

# The changed-line set is computed here (git is available) and handed to python
# as plain text, keeping the evaluator free of any git dependency.
CHANGED_LINES_FILE="$(mktemp)"
trap 'rm -f "$CHANGED_LINES_FILE"' EXIT

# -U0 yields hunks with no context, so every reported line is genuinely part of
# the change. Test files are excluded: we measure coverage OF production code,
# and counting test files would let a big untested change be diluted by the
# tests of something else.
#
# -w ignores whitespace-only changes. Without it, a pure `gofmt -w .` run marks
# realigned struct fields as "changed" and the gate demands tests for lines
# whose behavior did not change — verified: reformatting internal/mcp/setup.go
# reported 3/9 changed statements covered and failed the gate. Indentation
# carries no semantics in Go, so ignoring it removes the false positive without
# weakening the gate for real edits.
git diff -U0 -w "$BASE_REF" -- '*.go' ':(exclude)*_test.go' > "$CHANGED_LINES_FILE" 2>/dev/null || true

python3 - "$PROFILE" "$CHANGED_LINES_FILE" "$COVERAGE_TOTAL_BASELINE" "$DIFF_COVERAGE_MIN" <<'PYTHON'
import re
import subprocess
import sys

profile_path, diff_path, total_baseline_arg, diff_min_arg = sys.argv[1:5]
total_baseline = float(total_baseline_arg)
diff_min = float(diff_min_arg)

failed = False

# --- verdict 1: total ratchet ------------------------------------------------

total = None
try:
    output = subprocess.run(
        ["go", "tool", "cover", "-func=" + profile_path],
        capture_output=True, text=True, check=True,
    ).stdout
    for line in output.splitlines():
        if line.startswith("total:"):
            total = float(line.split()[-1].rstrip("%"))
except (subprocess.CalledProcessError, FileNotFoundError, ValueError):
    total = None

if total is None:
    print("❌ coverage gate: could not compute total coverage.")
    sys.exit(2)

print(f"📊 total coverage: {total:.1f}% (baseline {total_baseline:.1f}%)")
if total + 1e-9 < total_baseline:
    print(f"❌ total coverage dropped from {total_baseline:.1f}% to {total:.1f}%. "
          f"The ratchet only turns one way.")
    failed = True
elif total > total_baseline + 0.05:
    print(f"🎉 total coverage rose to {total:.1f}%. Raise COVERAGE_TOTAL_BASELINE "
          f"in .phanes/quality-baseline.env to lock the gain in.")

# --- parse the coverage profile ----------------------------------------------

# Each line is: <import/path/file.go>:<sl>.<sc>,<el>.<ec> <numStmts> <count>
covered = {}
profile_re = re.compile(r"^(.+):(\d+)\.\d+,(\d+)\.\d+ (\d+) (\d+)$")
with open(profile_path) as handle:
    for raw in handle:
        match = profile_re.match(raw.strip())
        if not match:
            continue
        path, start, end, _stmts, count = match.groups()
        # Profile paths are import paths; the diff uses repository-relative
        # paths. Match on the trailing path segments instead of guessing the
        # module prefix.
        for line_no in range(int(start), int(end) + 1):
            key = (path, line_no)
            covered[key] = covered.get(key, 0) + int(count)

def is_covered(rel_path, line_no):
    """A changed line counts as covered when any profile block containing it,
    for a file whose import path ends with rel_path, has a non-zero count."""
    seen = False
    for (path, profile_line), count in covered.items():
        if profile_line != line_no or not path.endswith(rel_path):
            continue
        seen = True
        if count > 0:
            return True, True
    return False, seen

# --- parse the diff ----------------------------------------------------------

changed = []
current = None
hunk_re = re.compile(r"^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@")
with open(diff_path) as handle:
    for raw in handle:
        if raw.startswith("+++ b/"):
            current = raw[6:].strip()
            continue
        if raw.startswith("@@") and current:
            match = hunk_re.match(raw)
            if not match:
                continue
            start = int(match.group(1))
            length = int(match.group(2) or 1)
            for offset in range(length):
                changed.append((current, start + offset))

# --- verdict 2: differential coverage ---------------------------------------

if not changed:
    print("📊 diff coverage: no production Go lines changed; nothing to measure.")
else:
    hits = 0
    misses = []
    measurable = 0
    per_file = {}
    for rel_path, line_no in changed:
        is_hit, in_profile = is_covered(rel_path, line_no)
        if not in_profile:
            # Not a statement (comment, blank, declaration, string literal) or
            # in a package with no coverage data. Nothing to judge.
            continue
        measurable += 1
        file_hits, file_total = per_file.get(rel_path, (0, 0))
        if is_hit:
            hits += 1
            per_file[rel_path] = (file_hits + 1, file_total + 1)
        else:
            misses.append((rel_path, line_no))
            per_file[rel_path] = (file_hits, file_total + 1)

    # Both verdicts need a minimum sample to mean anything. On a one-statement
    # change "0% covered" carries no information: it is noise, and noise trains
    # people to ignore the gate.
    MIN_STATEMENTS = 5

    if measurable == 0:
        print("📊 diff coverage: changed lines contain no measurable statements.")
    elif measurable < MIN_STATEMENTS:
        pct = 100.0 * hits / measurable
        print(f"📊 diff coverage: {hits}/{measurable} changed statements covered "
              f"({pct:.1f}%) — below the {MIN_STATEMENTS}-statement floor, not enforced.")
    else:
        pct = 100.0 * hits / measurable
        print(f"📊 diff coverage: {hits}/{measurable} changed statements covered "
              f"→ {pct:.1f}% (minimum {diff_min:.0f}%)")
        if pct + 1e-9 < diff_min:
            print("")
            print("❌ diff coverage FAILED. These changed lines are not exercised "
                  "by any test:")
            for rel_path, line_no in sorted(misses)[:40]:
                print(f"   {rel_path}:{line_no}")
            if len(misses) > 40:
                print(f"   ... and {len(misses) - 40} more")
            failed = True

        # PER-FILE CHECK — the aggregate percentage DILUTES. Verified: adding an
        # untested 8-statement function inside a 178-statement diff still scored
        # 92.1% and passed. A large well-tested change must not buy the right to
        # smuggle in an untested file.
        per_file_failures = []
        for rel_path in sorted(per_file):
            file_hits, file_total = per_file[rel_path]
            if file_total < MIN_STATEMENTS:
                continue
            file_pct = 100.0 * file_hits / file_total
            if file_pct + 1e-9 < diff_min:
                per_file_failures.append((rel_path, file_hits, file_total, file_pct))

        if per_file_failures:
            print("")
            print("❌ diff coverage FAILED per file. These files carry changed "
                  "code that tests do not reach:")
            for rel_path, file_hits, file_total, file_pct in per_file_failures:
                print(f"   {rel_path}: {file_hits}/{file_total} changed "
                      f"statements covered ({file_pct:.1f}%)")
            print("")
            print("The aggregate diff percentage can hide this: a large tested "
                  "change dilutes a small untested one.")
            failed = True

if failed:
    sys.exit(1)

print("✅ coverage gate passed.")
PYTHON
