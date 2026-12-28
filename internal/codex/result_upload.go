package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// This journal lives in the locked private pairing state, never in the
// agent's checkout. It contains neither presigned URLs nor the worker key.
type resultQueue struct {
	Project, Grant, Ticket string
	Created                int64
	Manifest               ResultManifest
	Build                  bool
	Building               bool
	Failed                 bool
	Receipts               []string
	UploadID               string
	Parts                  []resultPart
}

type resultPart struct {
	Number int    `json:"partNumber"`
	ETag   string `json:"etag"`
}

const resultPartSize int64 = 16 << 20

var (
	errTransfer    = errors.New("Private review transfer is pending")
	errRejected    = errors.New("Private review transfer was declined")
	signedFilePath = regexp.MustCompile(`^/v1/file\?t=[A-Za-z0-9_-]+\.[0-9a-f]{64}$`)
	queueName      = regexp.MustCompile(`^review-[0-9]+$`)
)

func (q *resultQueue) save(dir string) error {
	f, err := os.CreateTemp(dir, ".journal-")
	if err != nil {
		return errTransfer
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if json.NewEncoder(f).Encode(q) != nil || f.Sync() != nil || f.Close() != nil || os.Rename(f.Name(), filepath.Join(dir, "queue.json")) != nil {
		return errTransfer
	}
	return nil
}

// Dayguild receives only the compact manifest, never the body of a file.
func (w *Worker) resultControl(ctx context.Context, input object, reply any) error {
	resp, err := w.workerRequest(ctx, "results", input)
	if err != nil {
		return errTransfer
	}
	defer resp.Body.Close()
	if resp.StatusCode == 400 || resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404 || resp.StatusCode == 409 || resp.StatusCode == 410 || resp.StatusCode == 413 || resp.StatusCode == 422 {
		return errRejected
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 || err != nil || len(body) >= 1<<20 || json.Unmarshal(body, reply) != nil {
		return errTransfer
	}
	return nil
}

func (w *Worker) reserveExport(ctx context.Context, j Job, q *resultQueue) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for attempt := 0; attempt < 3; attempt++ {
		call, stop := context.WithTimeout(ctx, 3*time.Second)
		var reply struct{ Ticket string }
		err := w.resultControl(call, object{"op": "reserve", "id": j.ID, "lease": j.Lease}, &reply)
		stop()
		if err == errRejected {
			return errRejected
		}
		if err == nil && reply.Ticket != "" && len(reply.Ticket) <= 4096 {
			q.Ticket = reply.Ticket
			return nil
		}
		select {
		case <-ctx.Done():
			return errTransfer
		case <-time.After(time.Duration(attempt+1) * 300 * time.Millisecond):
		}
	}
	return errTransfer
}

func (w *Worker) ackResult(ctx context.Context, op, ticket string, receipts []string) error {
	data := object{"op": op, "ticket": ticket}
	if op == "finish" {
		data["receipts"] = receipts
	}
	var reply struct{ OK bool }
	if err := w.resultControl(ctx, data, &reply); err != nil {
		return err
	}
	if !reply.OK {
		return errTransfer
	}
	return nil
}

// One background consumer per locked pairing. A large cook or transfer cannot
// hold a job lease, start another agent turn or delay an ordinary worker claim.
func (w *Worker) publishResults(ctx context.Context) {
	retry := map[string]time.Time{}
	for ctx.Err() == nil {
		entries, err := os.ReadDir(w.State)
		if err != nil {
			log.Print("Could not check the private review queue.")
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			if !e.IsDir() || !queueName.MatchString(e.Name()) || retry[e.Name()].After(time.Now()) {
				continue
			}
			dir := filepath.Join(w.State, e.Name())
			err := w.resumeExport(ctx, dir)
			if err != nil {
				delay := time.Minute
				if errors.Is(err, errTransfer) {
					delay = 15 * time.Second
				}
				retry[e.Name()] = time.Now().Add(delay)
				if ctx.Err() == nil {
					log.Print("A private review is pending. Connect will recheck the transfer without repeating the agent turn.")
				}
			} else {
				delete(retry, e.Name())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (w *Worker) resumeExport(ctx context.Context, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errTransfer
	}
	var q resultQueue
	if err := readResultJSON(root, "queue.json", &q, 2<<20); err != nil || q.Ticket == "" || q.Project == "" || q.Grant == "" || len(q.Manifest.Files) > 64 || len(q.Receipts) > len(q.Manifest.Files) || len(q.Parts) > 1024 {
		root.Close()
		return errExport
	}
	p, allowed := w.Execution.Publishers[q.Project]
	if !allowed || p.Grant != q.Grant || time.Since(time.Unix(q.Created, 0)) > 7*24*time.Hour {
		q.Failed = true
	}
	if !q.Failed && q.Build {
		// Recheck authorization before starting a long cook. A crash mid-package
		// never authorizes a second invocation. Retain the independent previews.
		if err = w.ackResult(ctx, "check", q.Ticket, nil); err == errRejected {
			q.Failed = true
		} else if err != nil {
			root.Close()
			return err
		} else {
			interrupted := q.Building
			q.Building = true
			if q.save(dir) != nil {
				root.Close()
				return errTransfer
			}
			if interrupted || q.packageBuild(ctx, dir, p) != nil {
				q.Failed = len(q.Manifest.Files) == 0
				q.Manifest = withoutBuild(q.Manifest)
			}
			q.Building, q.Build = false, false
			if q.save(dir) != nil {
				root.Close()
				return errTransfer
			}
		}
	}
	if !q.Failed {
		err = w.transferResult(ctx, dir, root, p, &q)
		if errors.Is(err, errRejected) || errors.Is(err, errExport) {
			q.Failed = true
			if q.save(dir) != nil {
				root.Close()
				return errTransfer
			}
		}
	}
	root.Close()
	if q.Failed {
		err = w.ackResult(ctx, "fail", q.Ticket, nil)
		if err == errRejected {
			err = nil
		}
		if err == nil {
			log.Print("A private review was not published. Check project storage, permissions, packager and verification before requesting another result.")
		}
	}
	if err != nil {
		return err
	}
	if os.RemoveAll(dir) != nil {
		return errTransfer
	}
	return nil
}

func (w *Worker) transferResult(ctx context.Context, dir string, root *os.Root, p ResultPublisher, q *resultQueue) error {
	if len(q.Manifest.Files) == 0 {
		return errExport
	}
	if len(q.Receipts) < len(q.Manifest.Files) {
		var reply struct{ URLs []string }
		if err := w.resultControl(ctx, object{"op": "start", "ticket": q.Ticket, "manifest": q.Manifest}, &reply); err != nil {
			return err
		}
		if len(reply.URLs) != len(q.Manifest.Files) || !storageOrigin.MatchString(p.Origin) {
			return errRejected
		}
		for _, link := range reply.URLs {
			suffix, ok := strings.CutPrefix(link, p.Origin)
			if !ok || len(link) > 16384 || !signedFilePath.MatchString(suffix) {
				return errRejected
			}
		}
		for i := len(q.Receipts); i < len(q.Manifest.Files); i++ {
			file := q.Manifest.Files[i]
			if file.Kind == "build" && (!file.Verified || p.Packager == "") || !p.Source && (file.Kind == "source" || file.Kind == "diff") {
				return errRejected
			}
			receipt, err := w.uploadResult(ctx, dir, root, q, i, reply.URLs[i])
			if err != nil {
				return err
			}
			q.Receipts = append(q.Receipts, receipt)
			q.UploadID, q.Parts = "", nil
			if err := q.save(dir); err != nil {
				return err
			}
		}
	}
	return w.ackResult(ctx, "finish", q.Ticket, q.Receipts)
}

type storageReply struct {
	Receipt  string `json:"receipt"`
	UploadID string `json:"uploadId"`
	ETag     string `json:"etag"`
}

// Only use this client for the exact URL at the locally approved origin. It
// has no cookie jar, Dayguild bearer header or redirect capability.
func (w *Worker) storageCall(ctx context.Context, link, action, upload string, part int, data []byte) (storageReply, error) {
	var reply storageReply
	method, content := "POST", "application/json"
	if action == "" || action == "part" {
		method, content = "PUT", "application/octet-stream"
	}
	if action != "" {
		query := url.Values{"action": {action}}
		if upload != "" {
			query.Set("uploadId", upload)
		}
		if part > 0 {
			query.Set("partNumber", strconv.Itoa(part))
		}
		link += "&" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, link, bytes.NewReader(data))
	if err != nil {
		return reply, errTransfer
	}
	req.Header.Set("Content-Type", content)
	req.Header.Set("Cache-Control", "no-store")
	client := http.Client{Transport: w.client.Transport, Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return reply, errTransfer
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8192))
	if err != nil || len(body) >= 8192 || res.StatusCode != 200 || json.Unmarshal(body, &reply) != nil || len(reply.Receipt) > 256 || len(reply.ETag) > 512 || len(reply.UploadID) > 1024 {
		return storageReply{}, errTransfer
	}
	return reply, nil
}

func (w *Worker) uploadResult(ctx context.Context, dir string, root *os.Root, q *resultQueue, index int, link string) (string, error) {
	status, err := w.storageCall(ctx, link, "status", "", 0, nil)
	if err != nil || status.Receipt != "" {
		return status.Receipt, err
	}
	item := q.Manifest.Files[index]
	name := stagedName(index)
	f, info, err := openResult(root, name, maxResultFile)
	if err != nil {
		return "", errExport
	}
	defer f.Close()
	if info.Size() != item.Size || int64(len(q.Parts))*resultPartSize >= item.Size+resultPartSize {
		return "", errExport
	}
	hash := sha256.New()
	for remaining := item.Size; remaining > 0; remaining -= resultPartSize {
		if ctx.Err() != nil {
			return "", errTransfer
		}
		if _, err := io.CopyN(hash, f, min(remaining, resultPartSize)); err != nil {
			return "", errExport
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != item.SHA256 || !unchangedResult(root, name, f, info) {
		return "", errExport
	}
	buf := make([]byte, min(item.Size, resultPartSize))
	if item.Size > resultPartSize && q.UploadID == "" {
		created, err := w.storageCall(ctx, link, "create", "", 0, nil)
		if err != nil || created.UploadID == "" {
			return "", errTransfer
		}
		q.UploadID = created.UploadID
		if err := q.save(dir); err != nil {
			return "", err
		}
	}
	for offset := int64(len(q.Parts)) * resultPartSize; offset < item.Size; offset += resultPartSize {
		chunk := buf[:min(item.Size-offset, resultPartSize)]
		if _, err := f.ReadAt(chunk, offset); err != nil || !unchangedResult(root, name, f, info) {
			return "", errExport
		}
		if item.Size <= resultPartSize {
			small, err := w.storageCall(ctx, link, "", "", 0, chunk)
			if err != nil || small.Receipt == "" {
				return "", errTransfer
			}
			return small.Receipt, nil
		}
		number := len(q.Parts) + 1
		part, err := w.storageCall(ctx, link, "part", q.UploadID, number, chunk)
		if err != nil || part.ETag == "" {
			return "", errTransfer
		}
		q.Parts = append(q.Parts, resultPart{Number: number, ETag: part.ETag})
		if err := q.save(dir); err != nil {
			return "", err
		}
	}
	body, err := json.Marshal(object{"parts": q.Parts})
	if err != nil {
		return "", errExport
	}
	complete, err := w.storageCall(ctx, link, "complete", q.UploadID, 0, body)
	if err != nil || complete.Receipt == "" {
		return "", errTransfer
	}
	return complete.Receipt, nil
}
