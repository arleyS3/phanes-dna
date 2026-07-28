// Package qa holds the quality-gate verdict logic and the tests that guard it.
//
// Ring 5 (mutation) currently lives in scripts/mutation-gate.sh, which uses
// gremlins purely as the mutation engine and computes the verdict itself. The
// tests in this package execute that script against fixture reports so the
// policy is verified without paying for a real mutation run.
package qa
