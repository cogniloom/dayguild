package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var errStaleCheckout = errors.New("The isolated issue files are missing or changed. Review the current copy before accepting the result")

// Read an existing checkout without refreshing its index, fetching objects,
// running hooks or inheriting a user's repository and credentials. Bound Git
// output as well as file contents. A truncated listing is never evidence.
func reviewGit(ctx context.Context, dir string, args ...string) ([]byte, bool) {
	const limit = 256 << 10
	cmd := localGit(ctx, dir, append([]string{"-c", "core.untrackedCache=false"}, args...)...)
	cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=")
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(pipe, limit))
	pipe.Close()
	return b, cmd.Wait() == nil && err == nil && len(b) < limit && ctx.Err() == nil
}

// Hash only reviewable changes in this issue copy. Include the commit and
// staged object IDs even when the working file is unchanged between checks.
func workDigest(ctx context.Context, dir string) string {
	return inspectChanges(ctx, dir, nil)
}

func inspectChanges(ctx context.Context, dir string, rank *reviewInventory) string {
	return inspectCheckout(ctx, dir, rank, nil)
}

func inspectCheckout(ctx context.Context, dir string, rank *reviewInventory, correction *correctionState) string {
	if !standaloneRepository(dir) {
		return ""
	}
	for _, name := range []string{"config", "HEAD", "index"} {
		if st, err := os.Lstat(filepath.Join(dir, ".git", name)); err != nil || !st.Mode().IsRegular() {
			return ""
		}
	}
	// git status can invoke a checkout's clean filters. Inspect only the
	// local config first and reject executable filters or indirection.
	keys, ok := reviewGit(ctx, dir, "config", "--local", "--no-includes", "--null", "--name-only", "--list")
	if !ok {
		return ""
	}
	for key := range strings.SplitSeq(strings.ToLower(string(keys)), "\x00") {
		if strings.HasPrefix(key, "filter.") || strings.HasPrefix(key, "include") || strings.HasPrefix(key, "diff.") ||
			strings.HasSuffix(key, ".promisor") || key == "extensions.partialclone" || key == "core.worktree" ||
			key == "core.sparsecheckout" || key == "extensions.worktreeconfig" {
			return ""
		}
	}
	base, ok := reviewGit(ctx, dir, "rev-parse", "--verify", "HEAD^{commit}")
	if !ok {
		return ""
	}
	files, ok := reviewGit(ctx, dir, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=all")
	if !ok || len(files) == 0 || files[len(files)-1] != 0 {
		return ""
	}
	changes := strings.Split(string(files[:len(files)-1]), "\x00")
	if len(changes) > 512 {
		return ""
	}
	staged, ok := reviewGit(ctx, dir, "diff", "--cached", "--raw", "--no-abbrev", "--no-renames", "--no-ext-diff", "--ignore-submodules=all", "-z", "HEAD", "--")
	if !ok {
		return ""
	}
	slices.Sort(changes)
	if correction != nil {
		correction.head, correction.staged = string(base), sha256.Sum256(staged)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	h := sha256.New()
	var all io.Writer = h
	var packet *checkoutPacket
	var baseline hash.Hash
	if rank != nil && rank.candidate.PreviousCheckoutDigest != "" {
		packet = rank.candidate.receiptPacket(ctx, root, changes, strings.TrimSpace(string(base)))
		if packet == nil {
			return ""
		}
		baseline = sha256.New()
		all = io.MultiWriter(h, baseline)
	}
	all.Write(base)
	fmt.Fprintf(all, "%d:", len(staged))
	all.Write(staged)
	remaining := int64(32 << 20)
	for _, line := range changes {
		if len(line) < 4 || line[2] != ' ' || !filepath.IsLocal(line[3:]) || ctx.Err() != nil {
			return ""
		}
		name := line[3:]
		output := all
		var receiptHash hash.Hash
		var receiptFile string
		if packet != nil && strings.HasPrefix(filepath.ToSlash(name), packet.prefix) {
			receiptFile = strings.TrimPrefix(filepath.ToSlash(name), packet.prefix)
			if line[:2] != "??" || packet.hashes[receiptFile] == "" {
				return ""
			}
			receiptHash = sha256.New()
			output = h
		}
		fmt.Fprintf(output, "%d:%s:", len(line), line)
		st, err := root.Lstat(name)
		if os.IsNotExist(err) && strings.Contains(line[:2], "D") {
			output.Write([]byte("deleted\n"))
			continue
		}
		if err != nil || !st.Mode().IsRegular() || st.Size() > remaining {
			return ""
		}
		f, err := root.Open(name)
		if err != nil {
			return ""
		}
		actual, err := f.Stat()
		if err != nil || !os.SameFile(st, actual) || actual.Size() != st.Size() {
			f.Close()
			return ""
		}
		fmt.Fprintf(output, "%d:%d:", st.Mode(), st.Size())
		dest := output
		var data bytes.Buffer
		if receiptHash != nil {
			dest = io.MultiWriter(output, receiptHash)
		} else if rank != nil && st.Size() <= 1<<20 && filepath.Base(name) == "manifest.json" && strings.HasPrefix(filepath.ToSlash(name), ".dayguild-evidence/") {
			dest = io.MultiWriter(output, &data)
		}
		n, err := io.Copy(dest, io.LimitReader(f, st.Size()+1))
		after, statErr := f.Stat()
		if receiptHash != nil {
			if n == 0 || !unchangedResult(root, name, f, st) || !strings.EqualFold(packet.hashes[receiptFile], hex.EncodeToString(receiptHash.Sum(nil))) {
				f.Close()
				return ""
			}
			delete(packet.hashes, receiptFile)
		}
		f.Close()
		if err != nil || n != st.Size() || statErr != nil || !after.ModTime().Equal(st.ModTime()) || ctx.Err() != nil {
			return ""
		}
		if rank != nil {
			rank.observe(filepath.ToSlash(name), data.Bytes(), strings.TrimSpace(string(base)))
		}
		remaining -= n
	}
	if packet != nil {
		if len(packet.hashes) != 0 || hex.EncodeToString(baseline.Sum(nil)) != rank.candidate.PreviousCheckoutDigest {
			return ""
		}
		rank.bundle, rank.receipt = true, packet.digest
	}
	return hex.EncodeToString(h.Sum(nil))
}

// This ordering is a hint only. The gateway still checks every grant,
// allowance and receipt. Preserve queue order within each class, and never
// send a filename or file classification with the worker's proof.
type reviewInventory struct {
	candidate                    reviewCandidate
	receipt                      string
	bundle, source, tests, other bool
}

func (inv *reviewInventory) observe(path string, data []byte, revision string) {
	if strings.HasPrefix(path, ".dayguild-evidence/") {
		if len(data) == 0 || !evidenceKey.MatchString(inv.candidate.Key) || inv.candidate.Version <= 0 {
			return
		}
		sum := sha256.Sum256(data)
		expected := ".dayguild-evidence/" + inv.candidate.Key + "/" + hex.EncodeToString(sum[:]) + "/manifest.json"
		var m map[string]json.RawMessage
		var base string
		if path == expected && json.Unmarshal(data, &m) == nil && validSourceEvidence(m, inv.candidate.Key, inv.candidate.Version) &&
			json.Unmarshal(m["revision"], &base) == nil && base == revision {
			inv.bundle = true
		}
		return
	}
	name := strings.ToLower(path)
	switch filepath.Ext(name) {
	case ".md", ".txt", ".rst", ".mdx", ".adoc":
		return
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".java", ".rb", ".rs", ".kt", ".swift", ".sql", ".cs", ".cpp", ".php", ".mjs", ".vue", ".svelte":
		file := filepath.Base(name)
		if strings.Contains(file, ".spec.") || strings.Contains(file, ".test.") || strings.HasPrefix(file, "test_") ||
			strings.Contains(file, "_test.") || strings.Contains("/"+name, "/tests/") || strings.Contains("/"+name, "/__test__/") || strings.Contains("/"+name, "/__tests__/") {
			inv.tests = true
		} else {
			inv.source = true
		}
	default:
		inv.other = true
	}
}

func (inv reviewInventory) priority() int {
	switch {
	case inv.bundle:
		return 0
	case inv.source && inv.tests:
		return 1
	case inv.source || inv.tests || inv.other:
		return 2
	default:
		return 3
	}
}

type reviewCandidate struct {
	Key                    string `json:"key"`
	PreviousCheckoutDigest string `json:"previousCheckoutDigest,omitempty"`
	Version                int64  `json:"version"`
	ProjectID              string `json:"projectId"`
	RecordID               string `json:"recordId"`
}

// Only the issue-copy key and digests leave the machine. No filesystem paths,
// command output or file contents are included in the header.
func (w *Worker) checkoutKey(j Job) string {
	return strings.TrimPrefix(filepath.Base(w.issueRoot(j)), "issue-")
}

// Never create a copy or search the filesystem for other tasks. Only the
// idle dispatch loop updates the set of locally acknowledged issue proofs.
func (w *Worker) reviewable(parent context.Context, requests []reviewCandidate) string {
	w.checkoutReceipts = nil
	if len(requests) == 0 || len(requests) > 32 || !w.catalogReady || !w.Execution.Isolated ||
		w.installationID == "" || w.recoveryMode() != "ready" {
		return ""
	}
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	var ranked [4][]string
	seen := map[string]bool{}
	for _, req := range requests {
		if ctx.Err() != nil {
			break
		}
		if seen[req.RecordID] || !identifier.MatchString(req.ProjectID) || !identifier.MatchString(req.RecordID) {
			continue
		}
		seen[req.RecordID] = true
		j := Job{Kind: "task", ExecutionAllowed: true, ReviewOnly: true, Isolated: true,
			WorkspaceSourceID: w.managed[req.ProjectID], ProjectID: req.ProjectID, RecordID: req.RecordID}
		if j.WorkspaceSourceID == "" {
			continue
		}
		dir, err := w.workspace(j)
		if err != nil {
			continue
		}
		inventory := reviewInventory{candidate: req}
		if digest := inspectChanges(ctx, dir, &inventory); digest != "" {
			priority := inventory.priority()
			row := w.checkoutKey(j) + digest
			if inventory.receipt != "" {
				if w.checkoutReceipts == nil {
					w.checkoutReceipts = map[string]reviewInventory{}
				}
				w.checkoutReceipts[row] = inventory
				row += inventory.receipt
			}
			ranked[priority] = append(ranked[priority], row)
		}
	}
	return strings.Join(slices.Concat(ranked[:]...), ",")
}

func (w *Worker) offeredCheckout(j Job) bool {
	row := w.checkoutKey(j) + j.CheckoutDigest
	if packet, ok := w.checkoutReceipts[row]; ok {
		if !j.ReviewOnly || j.CheckoutCorrection {
			return false
		}
		row += packet.receipt
	}
	return w.catalogReady && w.Execution.Isolated && w.installationID != "" && w.recoveryMode() == "ready" &&
		len(j.CheckoutDigest) == 64 && slices.Contains(strings.Split(w.checkoutProofs, ","), row)
}

func (w *Worker) checkoutGrant(j Job) bool {
	if j.Kind != "task" || j.ReviewOnly == j.CheckoutCorrection || !j.Isolated || !j.ExecutionAllowed || j.Interactive ||
		j.HumanApproval || j.RecoveryEnabled || j.PublishResults || j.ThreadID != "" || j.AgentMCP || j.PersonalTools ||
		j.ChatMCPToken != "" || j.Operation != nil || len(j.ReceiptChecks) != 0 || !w.offeredCheckout(j) {
		return false
	}
	return w.offlineCheckoutProfile(j) == "" || j.ID != "" && j.Lease != "" && w.profileHome == "" && j.Poll == nil && !j.ReportCounts && j.APIKey == "" &&
		j.WorkerToken == "" && j.Mode == "" && identifier.MatchString(j.ProjectID) && j.WorkspaceSourceID != "" &&
		w.managed[j.ProjectID] == j.WorkspaceSourceID && identifier.MatchString(j.RecordID)
}

func (w *Worker) sameCheckout(parent context.Context, j Job) bool {
	if !w.checkoutGrant(j) {
		return false
	}
	dir, err := w.workspace(j)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	if packet, ok := w.checkoutReceipts[w.checkoutKey(j)+j.CheckoutDigest]; ok {
		// A later ignored file or hard link could leave Git's list
		// unchanged. Recheck the packet itself at both boundaries.
		inventory := reviewInventory{candidate: packet.candidate}
		return inspectChanges(ctx, dir, &inventory) == j.CheckoutDigest && inventory.receipt == packet.receipt
	}
	return workDigest(ctx, dir) == j.CheckoutDigest
}

// A terminal report must correspond to the same checkout as the lease.
// Preserve the thread and turn receipt, but discard any stale verdict.
func (w *Worker) confirmCheckout(ctx context.Context, j Job, e *Event) error {
	if j.CheckoutCorrection || !w.sameCheckout(ctx, j) {
		e.Type, e.Text, e.Outcome, e.Handoff, e.CheckoutDigest = "", "", "", "", ""
		return errStaleCheckout
	}
	e.CheckoutDigest = j.CheckoutDigest
	return nil
}
