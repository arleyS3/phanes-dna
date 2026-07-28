#!/bin/sh
# Phanes DNA — fuzz gate (Ring 6).
#
# Fuzz targets already run as ordinary unit tests over their seed corpus during
# `go test`, which is where they contribute coverage and kill mutants. This gate
# does the other half: it spends a bounded amount of time SEARCHING for inputs
# that violate the stated invariants.
#
# WHAT PROPERTIES ARE FOR — measured, not assumed: adding six property tests to
# internal/dna moved mutation efficacy only from 69.41% to 70.35%. Targeted
# assertions then moved it to 86.71%. Properties do not kill internal logic
# mutants, because a mutant can change behavior while still respecting the
# invariant. They guard different things:
#
#   - properties/fuzz: contract-level guarantees (the token ceiling is never
#     exceeded, a sandbox path never escapes the root) across an input SPACE;
#   - targeted tests: the specific behavior of branches.
#
# Both are needed. Neither substitutes for the other.
#
# Usage:
#   scripts/fuzz-gate.sh [seconds-per-target]
#
# Exit codes:
#   0  no invariant violated (or nothing to fuzz)
#   1  a target failed: a counterexample was found and written to testdata/fuzz
#   2  setup problem

set -e

FUZZTIME="${1:-${FUZZ_SECONDS:-20}}s"

if [ ! -f go.mod ]; then
  echo "ℹ️  fuzz gate: no go.mod detected; skipping (Go-only engine)." >&2
  exit 0
fi

if ! command -v go >/dev/null 2>&1; then
  echo "❌ fuzz gate: the 'go' toolchain is not installed." >&2
  exit 2
fi

echo "🎲 Phanes DNA: fuzzing invariants for ${FUZZTIME} per target..."

failed=0
found=0

# Discover targets from source rather than hardcoding a list, so a new
# FuzzXxx function is picked up without editing this script.
#
# Files and target names are read through redirection, NOT a pipe: a piped
# `while read` runs in a subshell, and the `failed` flag set inside it would be
# discarded when the loop ends.
files_list=$(mktemp)
targets_list=$(mktemp)
trap 'rm -f "$files_list" "$targets_list"' EXIT

grep -rl '^func Fuzz' --include='*_test.go' . 2>/dev/null > "$files_list" || true

while IFS= read -r file; do
  [ -n "$file" ] || continue
  package_dir="./$(dirname "$file" | sed 's|^\./||')"

  grep -oE '^func (Fuzz[A-Za-z0-9_]+)' "$file" | awk '{print $2}' > "$targets_list"

  while IFS= read -r target; do
    [ -n "$target" ] || continue
    found=$((found + 1))
    printf '   %s %s ... ' "$package_dir" "$target"

    # -run pins the seed corpus replay to this target too, so one slow target
    # cannot be charged the whole suite's time.
    if go test -run "^${target}\$" -fuzz "^${target}\$" -fuzztime "$FUZZTIME" \
        "$package_dir" >/tmp/phanes-fuzz-$$.log 2>&1; then
      echo "ok"
    else
      echo "FAILED"
      echo "" >&2
      echo "❌ fuzz gate: $target found a counterexample:" >&2
      tail -30 /tmp/phanes-fuzz-$$.log >&2
      echo "" >&2
      echo "   The failing input was written under testdata/fuzz/$target." >&2
      echo "   Commit it: it becomes a permanent regression test." >&2
      failed=1
    fi
    rm -f /tmp/phanes-fuzz-$$.log
  done < "$targets_list"
done < "$files_list"

if [ "$found" -eq 0 ]; then
  echo "ℹ️  fuzz gate: no Fuzz targets found; nothing to do." >&2
  exit 0
fi

if [ "$failed" -eq 1 ]; then
  exit 1
fi

echo "✅ fuzz gate: $found target(s) held their invariants."
