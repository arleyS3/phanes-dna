package githooks

import (
	"strings"
	"testing"
)

// Conventional Commits messages are made of a subject line, an optional body
// and optional footers, separated by blank lines. Only the SUBJECT carries the
// type/scope grammar, so validation must look at that line alone.
//
// This was found by dogfooding: the fail-closed commit-msg hook rejected a
// perfectly valid message with a body. The regex was applied to the whole
// message, and in Go `.` does not match a newline while `$` without the `(?m)`
// flag anchors at end of text — so every multi-line message failed.
func TestValidateCommitMessageAcceptsBodyAndFooters(t *testing.T) {
	rulesMd := "# Rules\n\n## 3. Git Conventions (LLM Evaluated)\n" +
		"- Commit messages must follow Conventional Commits specification.\n"

	tests := []struct {
		name    string
		msg     string
		wantErr bool
	}{
		{
			name:    "subject only",
			msg:     "feat(qa): add mutation gate",
			wantErr: false,
		},
		{
			name:    "subject with body",
			msg:     "feat(qa): add mutation gate\n\nThe gate scopes mutation testing to the diff.",
			wantErr: false,
		},
		{
			name:    "subject with multi-paragraph body",
			msg:     "fix(store): correct nil check\n\nFirst paragraph.\n\nSecond paragraph with detail.",
			wantErr: false,
		},
		{
			name:    "subject with footer",
			msg:     "feat(mcp): add tool\n\nBody text.\n\nRefs: #123",
			wantErr: false,
		},
		{
			name:    "subject with breaking change footer",
			msg:     "feat(api)!: change response shape\n\nBODY\n\nBREAKING CHANGE: the payload is now nested.",
			wantErr: false,
		},
		{
			name:    "trailing comment lines from git are ignored",
			msg:     "chore: tidy\n\n# Please enter the commit message for your changes.\n# On branch main",
			wantErr: false,
		},
		{
			name:    "invalid subject is still rejected even with a valid body",
			msg:     "made some changes\n\nfeat(qa): this looks valid but is in the body",
			wantErr: true,
		},
		{
			name:    "unknown type is rejected",
			msg:     "wibble(qa): not a real type",
			wantErr: true,
		},
		{
			name:    "missing description is rejected",
			msg:     "feat(qa):",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msgFile := writeTempCommitMsg(t, tc.msg)
			rulesFile := writeTempRules(t, rulesMd)

			err := ValidateCommitMessageFromFile(msgFile, rulesFile, nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateCommitMessageFromFile() error = %v, wantErr %v\nmessage:\n%s", err, tc.wantErr, tc.msg)
			}
		})
	}
}

// The scope must still be extracted from the subject when a body is present,
// otherwise the scope-vs-layer cross-check silently stops working on any real
// commit.
func TestExtractConventionalCommitScopeWithBody(t *testing.T) {
	scope := extractConventionalCommitScope("fix(store): correct nil check\n\nBody explaining why.")

	if scope != "store" {
		t.Errorf("scope = %q, want %q", scope, "store")
	}
}

// Gitmoji validation, when enabled, also applies to the subject line only.
func TestValidateCommitMessageGitmojiWithBody(t *testing.T) {
	rulesMd := "# Rules\n\n## 3. Git Conventions (LLM Evaluated)\n- Use gitmoji in commit messages.\n"

	msgFile := writeTempCommitMsg(t, ":sparkles: feat: add thing\n\nBody text here.")
	rulesFile := writeTempRules(t, rulesMd)

	if err := ValidateCommitMessageFromFile(msgFile, rulesFile, nil); err != nil {
		t.Errorf("a gitmoji subject with a body was rejected: %v", err)
	}

	badFile := writeTempCommitMsg(t, "feat: no emoji\n\nBody text here.")
	if err := ValidateCommitMessageFromFile(badFile, rulesFile, nil); err == nil {
		t.Error("a subject without a gitmoji was accepted")
	} else if !strings.Contains(err.Error(), "Gitmoji") {
		t.Errorf("unexpected error: %v", err)
	}
}
