package rulestest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunFile_InfersDocumentedRepositoryUIFixture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules_test.yaml")
	content := `
- name: "Repository should not depend on UI"
  code: |
    class Repo { void save() { new UI().alert(); } }
  should_fail: true
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := RunFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Outcomes) != 1 || !report.Outcomes[0].Passed || !report.Outcomes[0].Detected {
		t.Fatalf("unexpected report: %#v", report)
	}
}
