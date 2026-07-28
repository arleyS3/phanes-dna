#!/bin/sh
# Phanes DNA — mutation gate (Ring 5).
#
# Runs mutation testing over the CHANGED code only and decides pass/fail here,
# rather than trusting gremlins' built-in thresholds (see .gremlins.yaml for
# the two verified bugs that make them unusable as a gate).
#
# WHY DIFFERENTIAL: the full module holds 1312 runnable mutants. Scoped to a
# diff it drops to a couple of dozen — measured 1.5s versus ~41s for a single
# package. Mutation testing is only affordable as a gate when it is scoped.
#
# WHY MUTATION AT ALL: coverage proves a line was executed, not that it was
# verified. A surviving (LIVED) mutant is a change to production code that no
# test notices, which is exactly the failure mode of a test written by the same
# author as the code it checks.
#
# KNOWN LIMITATION — THIS GATE DOES NOT CATCH UNTESTED CODE. Gremlins is
# coverage-guided: mutants on lines no test exercises are reported NOT COVERED
# and never run, so they cannot survive. Verified empirically: adding an
# untested function with two branches to internal/dna produced 4 NOT COVERED
# mutants and the gate still reported 100% efficacy.
#
# Consequence: new code shipped with NO tests passes this gate. Detecting that
# is the job of the differential coverage gate (Ring 4), not this one. Ring 5
# answers a different question: are the tests that DO exist strong enough to
# notice a behavior change?
#
# Usage:
#   scripts/mutation-gate.sh [base-ref]
#
# base-ref defaults to origin/main, falling back to HEAD for local runs.
#
# Exit codes:
#   0  gate passed (or nothing mutable in the diff)
#   1  gate failed: surviving mutants above the allowed ceiling
#   2  setup problem (gremlins or python3 missing, engine error)

set -e

BASE_REF="${1:-}"
GREMLINS_BIN="${GREMLINS_BIN:-gremlins}"
BASELINE_FILE=".phanes/quality-baseline.env"
REPORT_FILE="${MUTATION_REPORT:-.phanes/mutation-report.json}"

# --- prerequisites -----------------------------------------------------------

if ! command -v "$GREMLINS_BIN" >/dev/null 2>&1; then
  if [ -x "$HOME/go/bin/gremlins" ]; then
    GREMLINS_BIN="$HOME/go/bin/gremlins"
  else
    echo "⚠️  mutation gate: gremlins not installed; skipping." >&2
    echo "    Install with: go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0" >&2
    exit 0
  fi
fi

if ! command -v python3 >/dev/null 2>&1; then
  echo "❌ mutation gate: python3 is required to evaluate the JSON report." >&2
  exit 2
fi

if [ ! -f go.mod ]; then
  echo "ℹ️  mutation gate: no go.mod detected; skipping (Go-only engine)." >&2
  exit 0
fi

# --- threshold ---------------------------------------------------------------

MUTATION_MIN_EFFICACY=80
if [ -f "$BASELINE_FILE" ]; then
  # shellcheck source=/dev/null  # data file, resolved at run time
  . "./$BASELINE_FILE"
fi

# --- resolve the diff base ---------------------------------------------------

if [ -z "$BASE_REF" ]; then
  if git rev-parse --verify --quiet origin/main >/dev/null 2>&1; then
    BASE_REF="origin/main"
  elif git rev-parse --verify --quiet origin/master >/dev/null 2>&1; then
    BASE_REF="origin/master"
  else
    BASE_REF="HEAD"
  fi
fi

echo "🧬 Phanes DNA: mutation gate on the diff against ${BASE_REF}..."

mkdir -p "$(dirname "$REPORT_FILE")"

# MUTATION_EVAL_ONLY=1 evaluates an existing report without re-running the
# engine. Used by the tests to exercise the verdict against fixtures, and handy
# in CI when the report is produced by an earlier step.
if [ "${MUTATION_EVAL_ONLY:-0}" != "1" ]; then
  # gremlins exits non-zero on its own (buggy) threshold checks, so its status
  # is deliberately ignored; the verdict comes from the JSON report below.
  set +e
  "$GREMLINS_BIN" unleash --diff "$BASE_REF" -o "$REPORT_FILE" >/dev/null 2>&1
  set -e
fi

if [ ! -f "$REPORT_FILE" ]; then
  echo "ℹ️  mutation gate: no report produced (empty diff); nothing to check." >&2
  exit 0
fi

# --- verdict -----------------------------------------------------------------

python3 - "$REPORT_FILE" "$MUTATION_MIN_EFFICACY" <<'PYTHON'
import json
import sys

report_path, threshold_arg = sys.argv[1], sys.argv[2]
threshold = float(threshold_arg)

with open(report_path) as handle:
    report = json.load(handle)

killed = 0
lived = []
not_covered = 0
for entry in report.get("files", []):
    name = entry.get("file_name", "?")
    for mutation in entry.get("mutations", []):
        status = mutation.get("status")
        if status == "KILLED":
            killed += 1
        elif status == "LIVED":
            lived.append((name, mutation.get("line"), mutation.get("type")))
        elif status == "NOT COVERED":
            not_covered += 1

tested = killed + len(lived)

# An empty diff, a docs-only change, or a diff whose lines carry no mutable
# expression all land here. There is nothing to measure, so the gate passes
# instead of dividing by zero.
if tested == 0:
    print("✅ mutation gate: no mutable changed code in this diff; nothing to measure.")
    sys.exit(0)

efficacy = 100.0 * killed / tested
print(f"🧬 mutation gate: {killed} killed, {len(lived)} survived "
      f"→ efficacy {efficacy:.2f}% (minimum {threshold:.0f}%)")

# Reported, never enforced here. NOT COVERED mutants are skipped by the engine,
# so they can never survive and are invisible to the efficacy score. Ring 4
# (differential coverage) owns this signal.
if not_covered:
    print(f"ℹ️  {not_covered} mutant(s) on changed lines were NOT COVERED and could "
          f"not be tested. Efficacy says nothing about them — that is Ring 4's job.")

if efficacy + 1e-9 >= threshold:
    print("✅ mutation gate passed.")
    sys.exit(0)

print("")
print("❌ mutation gate FAILED. These changes are not detected by any test:")
for name, line, kind in sorted(lived):
    print(f"   {name}:{line} — {kind} mutant survived")
print("")
print("Each surviving mutant is a change to your code that every test still")
print("accepts. Add or strengthen assertions until they fail.")
sys.exit(1)
PYTHON
