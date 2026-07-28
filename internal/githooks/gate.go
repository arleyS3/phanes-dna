package githooks

import "strings"

// bypassEnvVar is the single, explicit escape hatch for the fail-closed hooks.
//
// Git always lets a caller skip hooks with `--no-verify`, which leaves no
// trace at all. Rather than pretending hooks are unbypassable, Phanes DNA
// offers a bypass that IS recorded, so the escape is visible in review. The
// authoritative, non-bypassable gate is CI.
const bypassEnvVar = "PHANES_ALLOW_UNSAFE_COMMIT"

// bypassLogRelPath is the audit trail for bypassed gates, relative to the
// repository root. Git always invokes hooks from the top-level working
// directory, so a relative path resolves correctly.
const bypassLogRelPath = ".phanes/bypass.log"

// deprecatedStrictEnvVar was the legacy opt-in for blocking behavior. It is now
// ignored: the hooks block by default. It is still detected so that users
// relying on the old semantics get told the default flipped.
const deprecatedStrictEnvVar = "PHANES_STRICT_HOOKS"

// binaryResolutionFragment locates the phanes-dna binary, preferring a local
// development build. Shared by every generated hook.
const binaryResolutionFragment = `PHANES_BIN="phanes-dna"
if [ -x "./phanes-dna" ]; then
  PHANES_BIN="./phanes-dna"
elif [ -x "$HOME/.phanes-dna/bin/phanes-dna" ]; then
  PHANES_BIN="$HOME/.phanes-dna/bin/phanes-dna"
fi
`

// gateHelpersFragment defines the shared fail-closed decision helpers.
//
// The gate is deliberately NOT conditioned on any environment variable that an
// AI agent can unset (API keys, editor markers). The previous implementation
// keyed the block on those, which made `env -u ANTHROPIC_API_KEY git commit`
// enough to downgrade a hard block to a warning.
const gateHelpersFragment = `PHANES_GATE_FAILED=0
PHANES_BYPASS_LOG="` + bypassLogRelPath + `"

# Warn that the legacy opt-in no longer controls anything.
if [ -n "$` + deprecatedStrictEnvVar + `" ]; then
  echo "⚠️  Phanes DNA: ` + deprecatedStrictEnvVar + ` is deprecated and ignored. Hooks are fail-closed by default." >&2
  echo "    For a one-off audited bypass use: ` + bypassEnvVar + `=1" >&2
fi

phanes_gate_fail() {
  echo "❌ Phanes DNA: $1" >&2
  PHANES_GATE_FAILED=1
}

phanes_record_bypass() {
  mkdir -p "$(dirname "$PHANES_BYPASS_LOG")" 2>/dev/null

  # Each value is resolved into a variable before formatting. Inlining
  # "$(cmd || echo unknown)" is unsafe here: git rev-parse --abbrev-ref HEAD
  # prints "HEAD" AND exits non-zero on a repository with no commits, so the
  # fallback would append a second line and corrupt the audit record.
  phanes_ref=$(git symbolic-ref --short HEAD 2>/dev/null)
  if [ -z "$phanes_ref" ]; then
    phanes_ref=$(git rev-parse --short HEAD 2>/dev/null)
  fi
  if [ -z "$phanes_ref" ]; then
    phanes_ref="unknown"
  fi

  phanes_user=$(git config user.email 2>/dev/null)
  if [ -z "$phanes_user" ]; then
    phanes_user="unknown"
  fi

  printf '%s\thook=%s\tuser=%s\tref=%s\n' \
    "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    "$1" \
    "$phanes_user" \
    "$phanes_ref" \
    >> "$PHANES_BYPASS_LOG"
}

# phanes_gate_verdict decides the exit status. Fail-closed: any failed ring
# blocks unless an explicit, recorded bypass is present.
phanes_gate_verdict() {
  if [ "$PHANES_GATE_FAILED" -eq 0 ]; then
    return 0
  fi
  if [ -n "$` + bypassEnvVar + `" ]; then
    echo "🚨 Phanes DNA: GATE BYPASS ACTIVE — quality gate failed but $1 was allowed." >&2
    echo "   Recorded in $PHANES_BYPASS_LOG. CI will still reject these violations." >&2
    phanes_record_bypass "$1"
    return 0
  fi
  echo "🚨 Phanes DNA: $1 blocked by the quality gate." >&2
  echo "   Fix the issues above, or set ` + bypassEnvVar + `=1 to bypass (this is logged)." >&2
  return 1
}
`

// goRingsFragment builds the Go-stack quality rings.
//
// The go.mod probe happens at hook RUNTIME, not at install time, so the same
// generated hook degrades cleanly in a Java/TypeScript/Python repository
// instead of failing with "go: command not found". Additional stacks plug in
// as sibling fragments.
//
// withRace is reserved for pre-push: the race detector measured 11.17s cold
// versus 2.91s without it on this repository, which is too slow to pay on
// every commit.
func goRingsFragment(withRace bool) string {
	testCmd := "go test ./..."
	if withRace {
		// pre-push writes a coverage profile here so Ring 4 can evaluate it
		// without running the whole suite a second time.
		testCmd = "go test -race -coverprofile=" + coverageProfileRelPath + " -covermode=atomic ./..."
	}

	return `if [ -f go.mod ]; then
  if ! command -v go >/dev/null 2>&1; then
    phanes_gate_fail "go.mod found but the 'go' toolchain is not installed."
  else
    echo "🔬 Phanes DNA: running Go quality rings..."
` + goRingsBody(testCmd) + `  fi
else
  echo "ℹ️  Phanes DNA: no go.mod detected; Go quality rings skipped." >&2
fi
`
}

// goRingsBody holds the ring commands themselves, kept separate from the stack
// detection wrapper so neither function grows past the project's
// max_function_lines threshold.
func goRingsBody(testCmd string) string {
	return `
    # Ring 1a: formatting.
    phanes_unformatted=$(gofmt -l . 2>/dev/null)
    if [ -n "$phanes_unformatted" ]; then
      phanes_gate_fail "gofmt: these files are not formatted (run 'gofmt -w .'):"
      echo "$phanes_unformatted" >&2
    fi

    # Ring 1b: static analysis and compilation. Tests are skipped when these
    # fail, since a broken build makes test output pure noise.
    phanes_build_ok=1
    if ! go vet ./...; then
      phanes_gate_fail "go vet reported problems."
      phanes_build_ok=0
    fi
    if ! go build ./...; then
      phanes_gate_fail "go build failed."
      phanes_build_ok=0
    fi

    # Ring 2: the test suite.
    if [ "$phanes_build_ok" -eq 1 ]; then
      if ! ` + testCmd + `; then
        phanes_gate_fail "` + testCmd + ` failed."
      fi
    else
      echo "⏭️  Phanes DNA: skipping tests until the build is green." >&2
    fi
`
}

// architectureReviewFragment reports violations that intersect the given file
// list. filesVar is the name of a shell variable holding newline/space
// separated paths; label describes the change set in user-facing output.
//
// POLICY — the two finding classes are governed differently, matching CI:
//
//   - Layer/architecture violations BLOCK. Zero tolerance: there are none in
//     the repository today, so a new one is a genuine regression.
//   - Code-health findings only WARN. The repository carries 155 of them
//     across 52 files; blocking on those would reject nearly every commit and
//     drive everyone to a permanent bypass. Their ceiling is enforced by the
//     CI ratchet, which has the stored baseline needed to compare counts.
func architectureReviewFragment(filesVar, label string) string {
	return `if [ -n "$` + filesVar + `" ]; then
  phanes_violations=$($PHANES_BIN review --base origin/main 2>/dev/null)
  phanes_blocking=0
  phanes_warned=0
  for phanes_file in $` + filesVar + `; do
    # Each finding renders as a rule line followed by an indented
    # "Location: <file>" line, so -B 1 recovers the rule for this file.
    phanes_block=$(echo "$phanes_violations" | grep -B 1 "Location: $phanes_file" 2>/dev/null)
    if [ -z "$phanes_block" ]; then
      continue
    fi

    phanes_health=$(echo "$phanes_block" | grep 'code-health-' | grep -v '\[BLOCK\]')
    phanes_non_health=$(echo "$phanes_block" | grep '^ \[' | grep -v 'code-health-')
    phanes_new_health=$(echo "$phanes_block" | grep '^ \[' | grep 'code-health-' | grep '\[BLOCK\]')

    if [ -n "$phanes_health" ]; then
      if [ "$phanes_warned" -eq 0 ]; then
        echo "⚠️  Phanes DNA: code-health findings in your ` + label + ` (not blocking):" >&2
        phanes_warned=1
      fi
      echo "$phanes_health" >&2
    fi

    if [ -n "$phanes_non_health" ] || [ -n "$phanes_new_health" ]; then
      if [ "$phanes_blocking" -eq 0 ]; then
        echo "🚨 Phanes DNA: blocking violations in your ` + label + `:" >&2
        phanes_blocking=1
      fi
      if [ -n "$phanes_non_health" ]; then
        echo "$phanes_non_health" >&2
      fi
      if [ -n "$phanes_new_health" ]; then
        echo "$phanes_new_health" >&2
      fi
    fi
  done
  if [ "$phanes_blocking" -eq 1 ]; then
    phanes_gate_fail "blocking violations detected (zero tolerance for architecture or new code-health violations)."
  fi
fi
`
}

// buildPreCommitScript composes the pre-commit hook: fast rings only, so that
// commit latency stays low enough that nobody is tempted to uninstall it.
func buildPreCommitScript() string {
	return strings.Join([]string{
		"#!/bin/sh",
		"# Phanes DNA pre-commit hook (fail-closed quality gate).",
		"# Rings: gofmt, go vet, go build, go test, architecture review.",
		"# The race detector runs in pre-push instead, to keep this hook fast.",
		"",
		binaryResolutionFragment,
		gateHelpersFragment,
		"staged_files=$(git diff --cached --name-only)",
		"",
		goRingsFragment(false),
		architectureReviewFragment("staged_files", "staged files"),
		`phanes_gate_verdict "commit"`,
		"",
	}, "\n")
}

// coverageProfileRelPath is where the pre-push test ring writes its coverage
// profile so that Ring 4 can evaluate it without a second full test run.
const coverageProfileRelPath = ".phanes/coverage.out"

// coverageRingFragment wires Ring 4 into pre-push.
//
// COVERAGE_EVAL_ONLY reuses the profile the test ring just produced: measuring
// coverage means running the whole suite, and pre-push already did that for
// Ring 2. Running it twice would double the hook's cost for no new information.
const coverageRingFragment = `if [ -f scripts/coverage-gate.sh ] && [ -f go.mod ] && [ -f ` + coverageProfileRelPath + ` ]; then
  if ! COVERAGE_EVAL_ONLY=1 COVERAGE_PROFILE=` + coverageProfileRelPath + ` sh scripts/coverage-gate.sh; then
    phanes_gate_fail "coverage gate failed: changed code that no test reaches."
  fi
fi
`

// mutationRingFragment wires Ring 5 into pre-push.
//
// Scoped to the diff it costs about 2 seconds, which is affordable once per
// push but not once per commit. The script owns the verdict and already skips
// cleanly when the engine is missing or the repository is not Go; the go.mod
// and script probes here keep the hook silent on a fresh clone that has neither.
const mutationRingFragment = `if [ -f scripts/mutation-gate.sh ] && [ -f go.mod ]; then
  if ! sh scripts/mutation-gate.sh; then
    phanes_gate_fail "mutation gate failed: changed code that no test detects."
  fi
fi
`

// buildPrePushScript composes the pre-push hook: everything pre-commit does,
// plus the race detector, the coverage and mutation gates, and per-commit
// message validation. The cost is paid once per push rather than once per commit.
func buildPrePushScript() string {
	return strings.Join([]string{
		"#!/bin/sh",
		"# Phanes DNA pre-push hook (fail-closed quality gate).",
		"# Rings: gofmt, go vet, go build, go test -race, diff coverage,",
		"# mutation (diff-scoped), architecture review, and Conventional Commits",
		"# for every pushed commit.",
		"",
		binaryResolutionFragment,
		gateHelpersFragment,
		goRingsFragment(true),
		coverageRingFragment,
		mutationRingFragment,
		`# Collect the change set across every pushed ref before reviewing.
pushed_files=""
pushed_commits=""
while read -r local_ref local_sha remote_ref remote_sha; do
  # Skip branch deletions.
  if [ "$local_sha" = "0000000000000000000000000000000000000000" ]; then
    continue
  fi
  if [ "$remote_sha" = "0000000000000000000000000000000000000000" ]; then
    ref_files=$(git diff --name-only "$local_sha" --not --remotes 2>/dev/null || git diff --name-only HEAD~1 HEAD 2>/dev/null)
    ref_commits=$(git rev-list "$local_sha" --not --remotes 2>/dev/null || git rev-list -n 1 "$local_sha")
  else
    ref_files=$(git diff --name-only "$remote_sha".."$local_sha")
    ref_commits=$(git rev-list "$remote_sha".."$local_sha")
  fi
  pushed_files="$pushed_files $ref_files"
  pushed_commits="$pushed_commits $ref_commits"
done`,
		"",
		architectureReviewFragment("pushed_files", "pushed files"),
		`for phanes_commit in $pushed_commits; do
  if ! $PHANES_BIN review-commit-sha "$phanes_commit" >/dev/null 2>&1; then
    phanes_gate_fail "commit $phanes_commit has an invalid message (Conventional Commits)."
  fi
done`,
		"",
		`phanes_gate_verdict "push"`,
		"",
	}, "\n")
}

// buildCommitMsgScript composes the commit-msg hook. It shares the same
// fail-closed verdict path so that a bypass is consistent across hooks:
// otherwise an agent blocked here would fall back to `--no-verify`, which
// skips every hook and records nothing.
func buildCommitMsgScript() string {
	return strings.Join([]string{
		"#!/bin/sh",
		"# Phanes DNA commit-msg hook (fail-closed).",
		"",
		binaryResolutionFragment,
		gateHelpersFragment,
		`commit_msg_file=$1
if ! $PHANES_BIN review-commit "$commit_msg_file"; then
  phanes_gate_fail "commit message violates the project conventions."
fi`,
		"",
		`phanes_gate_verdict "commit"`,
		"",
	}, "\n")
}
