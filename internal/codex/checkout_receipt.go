package codex

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// A post-correction packet is append-only. Every exclusion from the old
// fingerprint must be a new untracked file in this one directory, and
// every excluded byte still contributes to the current fingerprint.
type checkoutPacket struct {
	prefix, digest string
	hashes         map[string]string
}

// Check the directory itself, including ignored entries. Git's listing
// alone would not reveal extra files, hidden links or empty directories.
// Never follow an unverified path supplied by a manifest.
func (p *checkoutPacket) exactFiles(root *os.Root) bool {
	dirs := map[string]bool{}
	for file := range p.hashes {
		var name string
		for i, part := range strings.Split(p.prefix+file, "/") {
			if i >= 16 || part == "" {
				return false
			}
			name = filepath.Join(name, part)
			if dirs[name] {
				continue
			}
			st, err := root.Lstat(name)
			if err != nil {
				return false
			}
			if filepath.ToSlash(name) == p.prefix+file {
				if !st.Mode().IsRegular() {
					return false
				}
			} else if st.IsDir() {
				dirs[name] = true
			} else {
				return false
			}
		}
	}
	for dir := range dirs {
		prefix := filepath.ToSlash(dir) + "/"
		if !strings.HasPrefix(prefix, p.prefix) {
			continue
		}
		f, err := root.Open(dir)
		if err != nil {
			return false
		}
		entries, err := f.ReadDir(513)
		f.Close()
		if err != nil || len(entries) == 0 || len(entries) > 512 {
			return false
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			key := strings.TrimPrefix(filepath.ToSlash(path), p.prefix)
			if !dirs[path] && p.hashes[key] == "" {
				return false
			}
		}
	}
	return true
}

// Map decoding silently overwrites duplicate keys. Require a single
// interpretation at every depth, including escaped filenames in sha256.
func uniqueReceiptKeys(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	delim, compound := token.(json.Delim)
	if !compound {
		return true
	}
	if delim != '{' && delim != '[' {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return false
			}
			seen[name] = true
		}
		if !uniqueReceiptKeys(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

// Parse only bytes which match the addressed manifest. The ordinary
// checkout scan below hashes the file again, detecting replacement.
func receiptManifest(root *os.Root, name, digest string, size int64) map[string]json.RawMessage {
	file, st, err := openResult(root, name, size)
	if err != nil {
		return nil
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, size+1))
	if err != nil || int64(len(raw)) != size || !unchangedResult(root, name, file, st) || !utf8.Valid(raw) {
		return nil
	}
	sum := sha256.Sum256(raw)
	var m map[string]json.RawMessage
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if hex.EncodeToString(sum[:]) != digest || !uniqueReceiptKeys(d, 0) || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// Read only manifest names already listed in this issue checkout. The
// packet's SHA-256, issue, version, HEAD, prior checkout and all file
// digests are validated locally. No packet data or paths go on the wire.
func (r reviewCandidate) receiptPacket(ctx context.Context, root *os.Root, changes []string, head string) *checkoutPacket {
	if !evidenceKey.MatchString(r.Key) || !sourceHash.MatchString(r.PreviousCheckoutDigest) {
		return nil
	}
	var packet *checkoutPacket
	prefix := ".dayguild-evidence/" + r.Key + "/"
	budget := int64(4 << 20)
	for _, change := range changes {
		path, ok := strings.CutPrefix(filepath.ToSlash(change), "?? "+prefix)
		digest, file, _ := strings.Cut(path, "/")
		if !ok || file != "manifest.json" || !sourceHash.MatchString(digest) || digest != strings.ToLower(digest) {
			continue
		}
		name := filepath.FromSlash(prefix + path)
		st, err := root.Lstat(name)
		if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > 1<<20 || st.Size() > budget || ctx.Err() != nil {
			return nil
		}
		budget -= st.Size()
		m := receiptManifest(root, name, digest, st.Size())
		var checkout, revision string
		if json.Unmarshal(m["checkoutSHA256"], &checkout) != nil || checkout != r.PreviousCheckoutDigest {
			continue
		}
		var hashes map[string]string
		if packet != nil || !validSourceEvidence(m, r.Key, r.Version) || json.Unmarshal(m["revision"], &revision) != nil || revision != head ||
			json.Unmarshal(m["sha256"], &hashes) != nil || len(hashes) >= 512 || hashes["manifest.json"] != "" {
			return nil
		}
		hashes["manifest.json"] = digest
		packet = &checkoutPacket{prefix: prefix + digest + "/", digest: digest, hashes: hashes}
	}
	if packet == nil || !packet.exactFiles(root) {
		return nil
	}
	return packet
}
