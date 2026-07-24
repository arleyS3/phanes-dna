# Commit Message Validation Specification

## Purpose

Validate commit messages against `PHANES_RULES.md` Git conventions, including an optional cross-check between the Conventional Commit scope and the architectural layer(s) of the diffed files.

## Requirements

### Requirement: Conventional Commits Format Check

`ValidateCommitMessageFromFile` MUST reject commit messages that do not match the Conventional Commits pattern when `PHANES_RULES.md` requires it.

#### Scenario: Valid conventional commit

- GIVEN `PHANES_RULES.md` requires Conventional Commits
- WHEN a commit message reads `fix(store): correct nil check`
- THEN validation MUST pass

#### Scenario: Invalid format rejected

- GIVEN `PHANES_RULES.md` requires Conventional Commits
- WHEN a commit message reads `updated stuff`
- THEN validation MUST return an error describing the expected format

### Requirement: Merge and Revert Commits Skip Validation

The system MUST skip all validation for auto-generated merge or revert commit messages.

#### Scenario: Merge commit bypassed

- GIVEN a commit message starting with `Merge branch`
- WHEN `ValidateCommitMessageFromFile` runs
- THEN it MUST return no error regardless of format or scope

### Requirement: Commit Scope vs Layer Cross-Check

`ValidateCommitMessageFromFile` SHOULD warn (not block) when the Conventional Commit scope does not match the architectural layer of the files changed in the commit's diff, when this cross-check is enabled.

#### Scenario: Scope matches changed files' layer

- GIVEN a commit `fix(store): ...` where all diffed files resolve to the `store` layer
- WHEN the scope-vs-layer cross-check runs
- THEN no warning is produced

#### Scenario: Scope mismatches changed files' layer

- GIVEN a commit `fix(store): ...` where all diffed files resolve to the `mcp` layer
- WHEN the scope-vs-layer cross-check runs
- THEN the system MUST emit a warning naming the declared scope and the detected layer(s)
- AND the commit MUST NOT be blocked because of this mismatch alone

#### Scenario: Diff spans multiple layers

- GIVEN a commit whose diffed files map to both `store` and `mcp` layers
- WHEN the scope-vs-layer cross-check runs
- THEN the system SHOULD warn only if the declared scope matches none of the detected layers

#### Scenario: Diff information unavailable

- GIVEN the cross-check cannot resolve the diffed files (e.g., no git context)
- WHEN `ValidateCommitMessageFromFile` runs
- THEN the system MUST skip the cross-check silently and MUST NOT fail the commit for that reason

### Requirement: Gitmoji Format Check

The system MUST reject commit messages lacking a leading Gitmoji when `PHANES_RULES.md` requires Gitmoji.

#### Scenario: Missing Gitmoji rejected

- GIVEN `PHANES_RULES.md` requires Gitmoji
- WHEN a commit message reads `feat: add login` with no emoji prefix
- THEN validation MUST return an error
