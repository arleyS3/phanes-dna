package analyzer

import (
	"path/filepath"
	"strings"
	"testing"
)

// Ring 6 — security invariant for sandbox path containment.
//
// resolveContainedRelativePath guards the pre-flight compilation sandbox: it
// decides whether a caller-supplied path is inside the project root. The caller
// is an AI agent via validate_code, so the input is untrusted by construction.
//
// A path-containment check is exactly the kind of code where example tests give
// false confidence: they cover the escapes the author thought of. The property
// below states the guarantee itself, so the fuzzer searches for the escapes
// nobody thought of.
// pathEscapeSeeds are the traversal shapes worth starting from: relative,
// absolute, mixed separators, redundant segments, null bytes and deep nesting.
// Extracted from the fuzz target to stay under max_function_lines.
var pathEscapeSeeds = []string{
	"main.go",
	"internal/dna/pack.go",
	"./main.go",
	"../outside.go",
	"../../etc/passwd",
	"/etc/passwd",
	"..",
	".",
	"",
	"a/../../b",
	"a/./b",
	"....//....//etc/passwd",
	"foo/../../../bar",
	"./../x",
	"dir//file.go",
	"\\..\\windows",
	"a\x00b",
	"ñ/../../x",
	strings.Repeat("a/", 40) + "f.go",
	strings.Repeat("../", 40) + "f.go",
}

func FuzzResolveContainedRelativePathNeverEscapes(f *testing.F) {
	for _, seed := range pathEscapeSeeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, filePath string) {
		root := t.TempDir()

		relPath, err := resolveContainedRelativePath(root, filePath)
		if err != nil {
			// Rejecting the input is always an acceptable outcome.
			return
		}

		// Accepted input must be a relative path that stays under root.
		if filepath.IsAbs(relPath) {
			t.Fatalf("accepted an absolute path %q for input %q", relPath, filePath)
		}

		resolved := filepath.Clean(filepath.Join(root, relPath))
		rootClean := filepath.Clean(root)

		if resolved == rootClean {
			t.Fatalf("accepted input %q resolving to the root itself (%q), not a file", filePath, resolved)
		}
		if !strings.HasPrefix(resolved, rootClean+string(filepath.Separator)) {
			t.Fatalf("PATH ESCAPE: input %q was accepted as %q, resolving to %q which is outside root %q",
				filePath, relPath, resolved, rootClean)
		}
	})
}

// The function must be deterministic: the same root and path always produce the
// same verdict. A containment check that varies is a check that cannot be
// reasoned about.
func FuzzResolveContainedRelativePathIsDeterministic(f *testing.F) {
	for _, seed := range []string{"main.go", "../x", "/abs", "a/../b", ""} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, filePath string) {
		root := t.TempDir()

		firstPath, firstErr := resolveContainedRelativePath(root, filePath)
		secondPath, secondErr := resolveContainedRelativePath(root, filePath)

		if (firstErr == nil) != (secondErr == nil) || firstPath != secondPath {
			t.Fatalf("non-deterministic verdict for %q: (%q, %v) then (%q, %v)",
				filePath, firstPath, firstErr, secondPath, secondErr)
		}
	})
}
