package evolution

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadManifestValid(t *testing.T) {
	root, manifest := validInbox(t, false)
	got := mustLoad(t, root, manifest)
	require(t, got.Version == ManifestVersion && got.Language == "java" && got.Profile == "spring-boot" && got.BaseSHA256 == strings.Repeat("a", 64), "normalized manifest = %#v", got)
	require(t, len(got.Candidates) == 2 && len(got.Candidates[0].Edits) == 3 && len(got.Candidates[0].CanonicalSHA256) == 64 && len(got.CanonicalSHA256) == 64, "loaded candidates/hashes = %#v", got)
}
func TestCanonicalHashesIgnoreOrdering(t *testing.T) {
	rootA, pathA := validInbox(t, false)
	rootB, pathB := validInbox(t, true)
	a, b := mustLoad(t, rootA, pathA), mustLoad(t, rootB, pathB)
	require(t, a.CanonicalSHA256 == b.CanonicalSHA256, "run hashes differ: %s != %s", a.CanonicalSHA256, b.CanonicalSHA256)
	require(t, a.Candidates[0].ID == "one" && b.Candidates[1].ID == "one" && a.Candidates[0].CanonicalSHA256 == b.Candidates[1].CanonicalSHA256 && a.Candidates[1].CanonicalSHA256 == b.Candidates[0].CanonicalSHA256, "candidate hashes differ: %#v != %#v", a.Candidates, b.Candidates)
}
func TestCanonicalHashesIgnoreContentTransportPath(t *testing.T) {
	rootA, pathA := validInbox(t, false)
	rootB, pathB := validInbox(t, false)
	noError(t, os.Rename(filepath.Join(rootB, "content/A.java"), filepath.Join(rootB, "content/renamed.java")))
	change("bundles/one.json", "content/A.java", "content/renamed.java")(t, rootB)
	a, b := mustLoad(t, rootA, pathA), mustLoad(t, rootB, pathB)
	require(t, a.Candidates[0].CanonicalSHA256 == b.Candidates[0].CanonicalSHA256 && a.CanonicalSHA256 == b.CanonicalSHA256, "semantic hashes changed with transport path: %#v != %#v", a, b)
	require(t, b.Candidates[0].Edits[0].ContentPath == "content/renamed.java" && b.Candidates[0].Edits[1].ContentPath == "content/renamed.java", "loaded content paths not preserved: %#v", b.Candidates[0].Edits)
}
func TestLoadManifestRejectsJSONAndSemantics(t *testing.T) {
	hashA, hashB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	tests := []struct {
		name   string
		mutate func(*testing.T, string)
		want   error
	}{
		{"unknown manifest field", change("manifest.json", `"version":`, `"extra":true,"version":`), ErrInvalidManifest},
		{"trailing bundle JSON", change("bundles/one.json", "]}", "]}{}"), ErrInvalidBundle},
		{"manifest version", change("manifest.json", ManifestVersion, "evolution.v2"), ErrUnsupportedVersion},
		{"bundle version", change("bundles/one.json", BundleVersion, "candidate.v2"), ErrUnsupportedVersion},
		{"duplicate candidate ID", change("manifest.json", `"id":"two"`, `"id":"one"`), ErrInvalidManifest},
		{"candidate ID mismatch", change("bundles/one.json", `"candidate_id":"one"`, `"candidate_id":"other"`), ErrInvalidBundle},
		{"duplicate target", change("bundles/one.json", "src/main/java/b/B.java", "src/main/java/a/A.java"), ErrInvalidBundle},
		{"too many candidates", tooManyCandidates, ErrInvalidManifest},
		{"invalid create semantics", change("bundles/one.json", `"operation":"create"`, fmt.Sprintf(`"operation":"create","expected_sha256":"%s"`, hashA)), ErrInvalidBundle},
		{"invalid base hash", change("manifest.json", strings.Repeat("A", 64), "xyz"), ErrInvalidManifest},
		{"invalid expected hash", change("bundles/one.json", strings.Repeat("B", 64), "xyz"), ErrInvalidBundle},
		{"invalid content hash", change("bundles/one.json", sum("class A {}\n"), "xyz"), ErrInvalidBundle},
		{"content hash mismatch", change("bundles/one.json", sum("class A {}\n"), hashB), ErrHashMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, manifest := validInbox(t, false)
			tt.mutate(t, root)
			assertError(t, root, manifest, tt.want)
		})
	}
}
func TestLoadManifestRejectsUnsafePaths(t *testing.T) {
	require(t, !portablePath(".."), `portablePath("..") = true, want false for manifest, bundle, and content references`)
	tests := []struct{ name, kind, old, value string }{
		{"manifest traversal", "manifest", "", "../manifest.json"}, {"manifest absolute", "manifest", "", "/manifest.json"}, {"manifest backslash", "manifest", "", `meta\manifest.json`},
		{"bundle traversal", "bundle", "bundles/one.json", "../one.json"}, {"bundle absolute", "bundle", "bundles/one.json", "/one.json"}, {"bundle backslash", "bundle", "bundles/one.json", `bundles\\one.json`},
		{"content traversal", "content", "content/A.java", "../A.java"}, {"content absolute", "content", "content/A.java", "/A.java"}, {"content backslash", "content", "content/A.java", `content\\A.java`},
		{"target traversal", "target", "src/main/java/a/A.java", "src/main/java/../A.java"}, {"target outside source", "target", "src/main/java/a/A.java", "src/test/java/A.java"}, {"target non-java", "target", "src/main/java/a/A.java", "src/main/java/A.txt"}, {"target protected", "target", "src/main/java/a/A.java", ".git/A.java"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, manifest := validInbox(t, false)
			if tt.kind == "manifest" {
				manifest = tt.value
			} else {
				file := "bundles/one.json"
				if tt.kind == "bundle" {
					file = "manifest.json"
				}
				change(file, tt.old, tt.value)(t, root)
			}
			assertError(t, root, manifest, ErrUnsafePath)
		})
	}
}
func TestLoadManifestRejectsSymlinks(t *testing.T) {
	cases := [][4]string{{"bundle parent", "bundles", "real-bundles", "bundles"}, {"bundle file", "bundles/one.json", "one.json", "bundles/one.json"}, {"content file", "content/A.java", "A.java", "content/A.java"}}
	for _, tt := range cases {
		t.Run(tt[0], func(t *testing.T) {
			root, manifest := validInbox(t, false)
			renameLink(t, root, tt[1], tt[2], tt[3])
			assertError(t, root, manifest, ErrUnsafePath)
		})
	}
}
func validInbox(t *testing.T, reverse bool) (string, string) {
	root := t.TempDir()
	a, c := "class A {}\n", "class C {}\n"
	writeFile(t, root, "content/A.java", a)
	writeFile(t, root, "content/C.java", c)
	create := fmt.Sprintf(`{"operation":"create","target_path":"src/main/java/a/A.java","content_path":"content/A.java","content_sha256":"%s"}`, sum(a))
	modify := fmt.Sprintf(`{"operation":"modify","target_path":"src/main/java/b/B.java","expected_sha256":"%s","content_path":"content/A.java","content_sha256":"%s"}`, strings.Repeat("B", 64), strings.ToUpper(sum(a)))
	remove := fmt.Sprintf(`{"operation":"delete","target_path":"src/main/java/c/Old.java","expected_sha256":"%s"}`, strings.Repeat("C", 64))
	parents, edits, refs := `"parent-b","parent-a"`, strings.Join([]string{create, modify, remove}, ","), `{"id":"one","bundle_path":"bundles/one.json"},{"id":"two","bundle_path":"bundles/two.json"}`
	if reverse {
		parents, edits, refs = `"parent-a","parent-b"`, strings.Join([]string{remove, modify, create}, ","), `{"id":"two","bundle_path":"bundles/two.json"},{"id":"one","bundle_path":"bundles/one.json"}`
	}
	writeFile(t, root, "bundles/one.json", fmt.Sprintf(`{"version":"%s","candidate_id":"one","generation":1,"parents":[%s],"edits":[%s]}`, BundleVersion, parents, edits))
	writeFile(t, root, "bundles/two.json", fmt.Sprintf(`{"version":"%s","candidate_id":"two","generation":0,"parents":[],"edits":[{"operation":"create","target_path":"src/main/java/c/C.java","content_path":"content/C.java","content_sha256":"%s"}]}`, BundleVersion, sum(c)))
	writeFile(t, root, "manifest.json", fmt.Sprintf(`{"version":"%s","language":"java","profile":"spring-boot","base_sha256":"%s","candidates":[%s]}`, ManifestVersion, strings.Repeat("A", 64), refs))
	return root, "manifest.json"
}
func change(file, old, new string) func(*testing.T, string) {
	return rewriteFile(file, func(value string) string { return strings.ReplaceAll(value, old, new) })
}
func rewriteFile(file string, update func(string) string) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		writeFile(t, root, file, update(read(t, filepath.Join(root, file))))
	}
}
func read(t *testing.T, p string) string { b, err := os.ReadFile(p); noError(t, err); return string(b) }
func tooManyCandidates(t *testing.T, root string) {
	refs := make([]string, 51)
	for i := range refs {
		refs[i] = fmt.Sprintf(`{"id":"%d","bundle_path":"bundles/one.json"}`, i)
	}
	change("manifest.json", `{"id":"one","bundle_path":"bundles/one.json"},{"id":"two","bundle_path":"bundles/two.json"}`, strings.Join(refs, ","))(t, root)
}
func writeFile(t *testing.T, root, file, content string) {
	noError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, file)), 0o755))
	noError(t, os.WriteFile(filepath.Join(root, file), []byte(content), 0o600))
}
func assertError(t *testing.T, root, manifest string, want error) {
	_, err := LoadManifest(root, manifest)
	require(t, errors.Is(err, want), "error = %v, want %v", err, want)
}
func renameLink(t *testing.T, root, old, moved, link string) {
	noError(t, os.Rename(filepath.Join(root, old), filepath.Join(root, moved)))
	if err := os.Symlink(filepath.Join(root, moved), filepath.Join(root, link)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}
func sum(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }
func mustLoad(t *testing.T, root, manifest string) LoadedManifest {
	got, err := LoadManifest(root, manifest)
	noError(t, err)
	return got
}
func noError(t *testing.T, err error) { require(t, err == nil, "%v", err) }
func require(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
