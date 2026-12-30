package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"
)

var evidenceKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,30}-[0-9]{1,14}$`)
var errManifest = errors.New("Use a regular JSON object file up to 1 MiB at .dayguild-evidence/KEY/SHA256/manifest.json")

// Read only the explicitly selected manifest. The reviewer independently
// checks the manifest and its referenced files in the assigned workspace.
func evidenceDigest(key, name string) (string, error) {
	path, err := filepath.Abs(name)
	if err != nil || filepath.Base(path) != "manifest.json" {
		return "", errManifest
	}
	dir := filepath.Dir(path)
	issue := filepath.Dir(dir)
	if filepath.Base(issue) != key || filepath.Base(filepath.Dir(issue)) != ".dayguild-evidence" {
		return "", errManifest
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return "", errManifest
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", errManifest
	}
	defer root.Close()
	file, info, err := openResult(root, "manifest.json", 1<<20)
	if err != nil {
		return "", errManifest
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(len(raw)) != info.Size() || !unchangedResult(root, "manifest.json", file, info) || !utf8.Valid(raw) {
		return "", errManifest
	}
	var manifest map[string]json.RawMessage
	if json.Unmarshal(raw, &manifest) != nil || manifest == nil {
		return "", errManifest
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	if filepath.Base(dir) != digest {
		return "", errors.New("Manifest SHA-256 does not match its directory")
	}
	return digest, nil
}

// VerifyEvidence submits a digest using the existing installation. This
// request cannot grant execution, select a checkout or start a worker.
func (w Worker) VerifyEvidence(ctx context.Context, key string, version int64, path string) (string, error) {
	if !evidenceKey.MatchString(key) || version < 1 {
		return "", errors.New("Use an uppercase issue key and a positive record version")
	}
	if !w.autonomous() {
		return "", errors.New("Verification requires local automatic execution and autonomy")
	}
	if err := w.ValidateExecution(); err != nil {
		return "", err
	}
	if err := w.prepareGateway(); err != nil {
		return "", err
	}
	id, err := InstallationID(w.State)
	if err != nil || id == "" {
		return "", errors.New("Current pairing has no valid Connect installation")
	}
	w.installationID = id
	digest, err := evidenceDigest(key, path)
	if err != nil {
		return "", err
	}
	resp, err := w.workerRequest(ctx, "evidence", object{"key": key, "version": version, "digest": digest})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", errors.New("Verification denied. Check the pairing and delegated review permissions")
	case http.StatusConflict:
		return "", errors.New("Verification unavailable for this assignment or record version")
	default:
		return "", fmt.Errorf("Verification request failed (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	var reply struct{ State string }
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &reply) != nil {
		return "", errGateway
	}
	switch reply.State {
	case "queued", "running", "done":
		return reply.State, nil
	default:
		return "", errGateway
	}
}
