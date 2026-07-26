package evolution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	ManifestVersion = "evolution.v1"
	BundleVersion   = "candidate.v1"
	maxJSONSize     = 1 << 20
	maxContentSize  = 8 << 20
)

var (
	ErrUnsupportedVersion = errors.New("unsupported evolution version")
	ErrInvalidManifest    = errors.New("invalid evolution manifest")
	ErrInvalidBundle      = errors.New("invalid candidate bundle")
	ErrUnsafePath         = errors.New("unsafe inbox path")
	ErrHashMismatch       = errors.New("content hash mismatch")
)

type candidateReference struct {
	ID         string `json:"id"`
	BundlePath string `json:"bundle_path"`
}
type manifestDocument struct {
	Version    string               `json:"version"`
	Language   string               `json:"language"`
	Profile    string               `json:"profile"`
	BaseSHA256 string               `json:"base_sha256"`
	Candidates []candidateReference `json:"candidates"`
}
type Edit struct {
	Operation      string `json:"operation"`
	TargetPath     string `json:"target_path"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	ContentPath    string `json:"content_path,omitempty"`
	ContentSHA256  string `json:"content_sha256,omitempty"`
}
type LoadedCandidate struct {
	Version         string   `json:"version"`
	ID              string   `json:"candidate_id"`
	BundlePath      string   `json:"-"`
	Generation      int      `json:"generation"`
	Parents         []string `json:"parents"`
	Edits           []Edit   `json:"edits"`
	CanonicalSHA256 string   `json:"-"`
}
type LoadedManifest struct {
	Version, Language, Profile, BaseSHA256, CanonicalSHA256 string
	Candidates                                              []LoadedCandidate
}

func LoadManifest(inboxRoot, manifestPath string) (LoadedManifest, error) {
	data, err := containedRegularFile(inboxRoot, manifestPath, maxJSONSize)
	if err != nil {
		return LoadedManifest{}, err
	}
	var document manifestDocument
	if err := strictDecode(data, &document); err != nil {
		return LoadedManifest{}, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if document.Version != ManifestVersion {
		return LoadedManifest{}, fmt.Errorf("%w: manifest %q", ErrUnsupportedVersion, document.Version)
	}
	if document.Language != "java" || (document.Profile != "plain-java" && document.Profile != "spring-boot") || len(document.Candidates) < 1 || len(document.Candidates) > 50 {
		return LoadedManifest{}, fmt.Errorf("%w: language, profile, or candidate count", ErrInvalidManifest)
	}
	document.BaseSHA256, err = normalizedSHA(document.BaseSHA256)
	if err != nil {
		return LoadedManifest{}, fmt.Errorf("%w: base_sha256", ErrInvalidManifest)
	}
	loaded := LoadedManifest{Version: document.Version, Language: document.Language, Profile: document.Profile, BaseSHA256: document.BaseSHA256}
	seen := make(map[string]bool, len(document.Candidates))
	for _, reference := range document.Candidates {
		if reference.ID == "" || strings.TrimSpace(reference.ID) != reference.ID || seen[reference.ID] {
			return LoadedManifest{}, fmt.Errorf("%w: duplicate or empty candidate ID %q", ErrInvalidManifest, reference.ID)
		}
		seen[reference.ID] = true
		candidate, err := loadCandidate(inboxRoot, reference)
		if err != nil {
			return LoadedManifest{}, err
		}
		loaded.Candidates = append(loaded.Candidates, candidate)
	}
	loaded.CanonicalSHA256 = runHash(loaded)
	return loaded, nil
}
func loadCandidate(root string, reference candidateReference) (LoadedCandidate, error) {
	data, err := containedRegularFile(root, reference.BundlePath, maxJSONSize)
	if err != nil {
		return LoadedCandidate{}, err
	}
	var candidate LoadedCandidate
	if err := strictDecode(data, &candidate); err != nil {
		return LoadedCandidate{}, fmt.Errorf("%w: %v", ErrInvalidBundle, err)
	}
	if candidate.Version != BundleVersion {
		return LoadedCandidate{}, fmt.Errorf("%w: bundle %q", ErrUnsupportedVersion, candidate.Version)
	}
	if candidate.ID != reference.ID || candidate.Generation < 0 || len(candidate.Edits) < 1 || len(candidate.Edits) > 100 {
		return LoadedCandidate{}, fmt.Errorf("%w: identity, generation, or edit count", ErrInvalidBundle)
	}
	candidate.BundlePath = reference.BundlePath
	seen := make(map[string]bool, len(candidate.Edits))
	for i := range candidate.Edits {
		if err := validateEdit(root, &candidate.Edits[i]); err != nil {
			return LoadedCandidate{}, fmt.Errorf("candidate %q edit %d: %w", reference.ID, i, err)
		}
		if seen[candidate.Edits[i].TargetPath] {
			return LoadedCandidate{}, fmt.Errorf("%w: duplicate target %q", ErrInvalidBundle, candidate.Edits[i].TargetPath)
		}
		seen[candidate.Edits[i].TargetPath] = true
	}
	sort.Strings(candidate.Parents)
	sort.Slice(candidate.Edits, func(i, j int) bool { return candidate.Edits[i].TargetPath < candidate.Edits[j].TargetPath })
	canonical := candidate
	canonical.Edits = append([]Edit(nil), candidate.Edits...)
	for i := range canonical.Edits {
		canonical.Edits[i].ContentPath = ""
	}
	candidate.CanonicalSHA256 = jsonHash(canonical)
	return candidate, nil
}
func validateEdit(root string, edit *Edit) error {
	if !portablePath(edit.TargetPath) || !strings.HasPrefix(edit.TargetPath, "src/main/java/") || !strings.HasSuffix(edit.TargetPath, ".java") {
		return fmt.Errorf("%w: target %q", ErrUnsafePath, edit.TargetPath)
	}
	hasContent := edit.ContentPath != "" && edit.ContentSHA256 != ""
	switch {
	case edit.Operation == "create" && edit.ExpectedSHA256 == "" && hasContent:
	case edit.Operation == "modify" && edit.ExpectedSHA256 != "" && hasContent:
	case edit.Operation == "delete" && edit.ExpectedSHA256 != "" && edit.ContentPath == "" && edit.ContentSHA256 == "":
	default:
		return fmt.Errorf("%w: invalid %s operation", ErrInvalidBundle, edit.Operation)
	}
	var err error
	if edit.ExpectedSHA256 != "" {
		edit.ExpectedSHA256, err = normalizedSHA(edit.ExpectedSHA256)
		if err != nil {
			return fmt.Errorf("%w: expected_sha256", ErrInvalidBundle)
		}
	}
	if !hasContent {
		return nil
	}
	edit.ContentSHA256, err = normalizedSHA(edit.ContentSHA256)
	if err != nil {
		return fmt.Errorf("%w: content_sha256", ErrInvalidBundle)
	}
	content, err := containedRegularFile(root, edit.ContentPath, maxContentSize)
	if err != nil {
		return err
	}
	actual := sha256.Sum256(content)
	if hex.EncodeToString(actual[:]) != edit.ContentSHA256 {
		return fmt.Errorf("%w: %s", ErrHashMismatch, edit.ContentPath)
	}
	return nil
}
func strictDecode(data []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("trailing JSON value")
	}
	return nil
}
func containedRegularFile(root, relative string, limit int64) ([]byte, error) {
	if !portablePath(relative) {
		return nil, fmt.Errorf("%w: %q", ErrUnsafePath, relative)
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve root", ErrUnsafePath)
	}
	info, err := os.Lstat(absoluteRoot)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: inbox root", ErrUnsafePath)
	}
	current, parts := absoluteRoot, strings.Split(relative, "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err = os.Lstat(current)
		if err != nil || info.Mode()&os.ModeSymlink != 0 || (i < len(parts)-1 && !info.IsDir()) {
			return nil, fmt.Errorf("%w: %s", ErrUnsafePath, relative)
		}
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%w: %s must be a bounded regular file", ErrUnsafePath, relative)
	}
	data, err := os.ReadFile(current)
	if err != nil {
		return nil, fmt.Errorf("%w: read %s", ErrUnsafePath, relative)
	}
	return data, nil
}
func portablePath(value string) bool {
	return value != "" && value != ".." && (len(value) < 2 || value[1] != ':') && !strings.Contains(value, "\\") && !path.IsAbs(value) && path.Clean(value) == value && value != "." && !strings.HasPrefix(value, "../")
}
func normalizedSHA(value string) (string, error) {
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != sha256.Size {
		return "", errors.New("SHA-256 must be 64 hex characters")
	}
	return strings.ToLower(value), nil
}

type candidateHashPair struct{ ID, SHA256 string }
type canonicalRun struct {
	Version, Language, Profile, BaseSHA256 string
	Candidates                             []candidateHashPair
}

func runHash(manifest LoadedManifest) string {
	pairs := make([]candidateHashPair, len(manifest.Candidates))
	for i, candidate := range manifest.Candidates {
		pairs[i] = candidateHashPair{candidate.ID, candidate.CanonicalSHA256}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].ID < pairs[j].ID })
	return jsonHash(canonicalRun{manifest.Version, manifest.Language, manifest.Profile, manifest.BaseSHA256, pairs})
}
func jsonHash(value any) string {
	data, _ := json.Marshal(value)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
