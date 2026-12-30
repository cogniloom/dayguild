package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var evidenceKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,30}-[0-9]{1,14}$`)
var sourceRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)
var sourceHash = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
var projectWorkspace = regexp.MustCompile(`^project-[0-9a-f]{64}$`)
var isolatedWorkspace = regexp.MustCompile(`^issue-[0-9a-f]{64}$`)
var errManifest = errors.New("Use a regular JSON object file up to 1 MiB at .dayguild-evidence/KEY/SHA256/manifest.json")

func evidenceDigest(key, name string) (string, error) {
	return checkedEvidenceDigest(key, name, nil, 0)
}

// Read only the explicitly selected manifest. The reviewer independently
// checks the manifest and its referenced files in the assigned workspace.
func checkedEvidenceDigest(key, name string, supply *Execution, version int64) (string, error) {
	path, err := filepath.Abs(name)
	if err != nil || filepath.Base(path) != "manifest.json" {
		return "", errManifest
	}
	dir := filepath.Dir(path)
	issue := filepath.Dir(dir)
	if filepath.Base(issue) != key || filepath.Base(filepath.Dir(issue)) != ".dayguild-evidence" {
		return "", errManifest
	}
	if supply != nil && !supply.supplyWorkspace(filepath.Dir(filepath.Dir(issue))) {
		return "", errors.New("Choose a manifest in an existing project workspace for this pairing")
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
	if supply != nil && !validSourceEvidence(manifest, key, version) {
		return "", errors.New("Source evidence requires the matching issue and recordVersion, a lowercase 40-hex revision and a nonempty sha256 file map")
	}
	return digest, nil
}

// Never create or bind a project from a manifest. Connect can check the
// local workspace, while the gateway checks the assignment and installation.
func (x Execution) supplyWorkspace(dir string) bool {
	if filepath.Dir(dir) == x.Root && projectWorkspace.MatchString(filepath.Base(dir)) {
		return true
	}
	for _, path := range x.Projects {
		if path == dir {
			return true
		}
	}
	if x.Isolated {
		parent := filepath.Dir(dir)
		return filepath.Base(dir) == "checkout" && filepath.Dir(parent) == x.Root && isolatedWorkspace.MatchString(filepath.Base(parent))
	}
	for _, path := range x.Sources {
		if path == dir {
			return true
		}
	}
	return false
}

func validSourceEvidence(m map[string]json.RawMessage, key string, version int64) bool {
	var issue, revision string
	var v int64
	var hashes map[string]string
	if json.Unmarshal(m["issue"], &issue) != nil || issue != key ||
		json.Unmarshal(m["recordVersion"], &v) != nil || v < 1 || v != version ||
		json.Unmarshal(m["revision"], &revision) != nil || !sourceRevision.MatchString(revision) ||
		json.Unmarshal(m["sha256"], &hashes) != nil || len(hashes) == 0 {
		return false
	}
	for name, hash := range hashes {
		if !fs.ValidPath(name) || name == "." || strings.TrimSpace(name) == "" ||
			strings.ContainsAny(name, "\\\x00\r\n:") || !filepath.IsLocal(name) || !sourceHash.MatchString(hash) {
			return false
		}
	}
	return true
}

// VerifyEvidence submits a digest using the existing installation. This
// request cannot grant execution, select a checkout or start a worker.
func (w Worker) VerifyEvidence(ctx context.Context, key string, version int64, path string) (string, error) {
	return w.submitEvidence(ctx, key, version, path, false)
}

// SupplyEvidence requests a specialist follow-up on an existing assignment.
// Only the key, version and digest leave this machine.
func (w Worker) SupplyEvidence(ctx context.Context, key string, version int64, path string) (string, error) {
	return w.submitEvidence(ctx, key, version, path, true)
}

func (w Worker) submitEvidence(ctx context.Context, key string, version int64, path string, supply bool) (string, error) {
	action, route := "Verification", "evidence"
	if supply {
		action, route = "Source evidence", "supply"
	}
	if !evidenceKey.MatchString(key) || version < 1 {
		return "", errors.New("Use an uppercase issue key and a positive record version")
	}
	if !w.autonomous() {
		return "", errors.New(action + " requires local automatic execution and autonomy")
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
	var digest string
	if supply {
		digest, err = checkedEvidenceDigest(key, path, &w.Execution, version)
	} else {
		digest, err = evidenceDigest(key, path)
	}
	if err != nil {
		return "", err
	}
	resp, err := w.workerRequest(ctx, route, object{"key": key, "version": version, "digest": digest})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", errors.New(action + " denied. Check the pairing and delegated review permissions")
	case http.StatusConflict:
		return "", errors.New(action + " unavailable for this assignment or record version")
	default:
		return "", fmt.Errorf("%s request failed (HTTP %d)", action, resp.StatusCode)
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
