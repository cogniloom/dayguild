package core

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/cogniloom/dayguild/internal/sqlite"
)

type TaskRead struct {
	ID   string `json:"id"`
	File string `json:"file,omitempty"`
}
type TaskSave struct {
	Record
	Uploads []TaskUpload `json:"uploads,omitempty"`
}
type TaskUpload struct {
	Token string `json:"token"`
	Name  string `json:"name"`
	Alt   string `json:"alt,omitempty"`
	Data  string `json:"data"`
}

var fileRef = regexp.MustCompile(`\[\[asset:([0-9a-f]{16})\]\]`)

const (
	maxTaskFiles  = 12
	maxTaskBytes  = 1 << 20
	maxTaskPixels = 12_000_000
)

type preparedTaskFile struct {
	TaskUpload
	media        string
	size, pixels int
}

// Limit simultaneous full decodes across tenants. Each one can allocate
// several bytes per pixel even for a very small compressed PNG.
var taskImageSlots = make(chan struct{}, 2)

// Validate caller-supplied bytes after ordinary command authorization but
// before taking the store write lock. Existing files are counted at commit.
func (s *TaskSave) prepareUploads() ([]preparedTaskFile, error) {
	if len(s.Uploads) > maxTaskFiles {
		return nil, Bad("At most 12 files per task.")
	}
	remaining, pixels := maxTaskBytes, maxTaskPixels
	var files []preparedTaskFile
	for _, u := range s.Uploads {
		if len(u.Token) != 16 || !strings.Contains(s.Description, "[[asset:"+u.Token+"]]") {
			return nil, Bad("Each upload needs its own new description reference.")
		}
		if strings.TrimSpace(u.Name) == "" || len(u.Name) > 180 || strings.ContainsAny(u.Name, `/\:*?"<>|`) || strings.Trim(u.Name, " .") != u.Name || strings.IndexFunc(u.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
			return nil, Bad("Choose a plain file name without path separators.")
		}
		if len(u.Data) > base64.StdEncoding.EncodedLen(remaining) || strings.ContainsAny(u.Data, "\r\n") {
			return nil, Bad("Supply nonempty base64 files up to 1 MiB per task.")
		}
		b, err := base64.StdEncoding.Strict().DecodeString(u.Data)
		if err != nil || len(b) == 0 || len(b) > remaining {
			return nil, Bad("Supply nonempty base64 files up to 1 MiB per task.")
		}
		remaining -= len(b)
		f := preparedTaskFile{TaskUpload: u, size: len(b), media: "application/octet-stream"}
		if u.Alt != "" {
			cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
			if len(u.Alt) > 500 || strings.TrimSpace(u.Alt) == "" || err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > pixels/cfg.Height {
				return nil, Bad("Use JPEG or PNG with descriptive alt text and at most 12 megapixels per task.")
			}
			f.media, f.pixels = "image/"+format, cfg.Width*cfg.Height
			pixels -= f.pixels
			if !completeTaskImage(b) {
				return nil, Bad("Incomplete inline image.")
			}
		}
		files = append(files, f)
	}
	return files, nil
}

func completeTaskImage(b []byte) bool {
	taskImageSlots <- struct{}{}
	defer func() { <-taskImageSlots }()
	_, _, err := image.Decode(bytes.NewReader(b))
	return err == nil
}

// Canonical record JSON has literal brackets. Decode any unicode escapes
// before ruling out a reference in imported or older serialized records.
func mayContainTaskFile(raw json.RawMessage) bool {
	return bytes.Contains(raw, []byte("[[asset:")) || bytes.Contains(raw, []byte(`\u`))
}

// Run against the final record in the entity transaction, including batch edits.
// Bytes never enter record lists, activity or mutation results.
func (t *Tx) syncTaskFiles(c *sqlite.Conn, id string, raw json.RawMessage) error {
	old := t.store.docs["record"][id]
	uploads := t.uploads[id]
	if len(uploads) == 0 && !mayContainTaskFile(raw) && !mayContainTaskFile(old) {
		return nil
	}
	var rec, prev struct{ BaseID, Description string }
	if raw != nil {
		if err := json.Unmarshal(raw, &rec); err != nil {
			return err
		}
	}
	if old != nil {
		if err := json.Unmarshal(old, &prev); err != nil {
			return err
		}
	}
	if len(uploads) == 0 && (rec.Description == prev.Description || !fileRef.MatchString(prev.Description) && !fileRef.MatchString(rec.Description)) {
		return nil
	}
	refs := map[string]int{}
	for _, m := range fileRef.FindAllStringSubmatch(rec.Description, -1) {
		refs[m[1]]++
	}
	rows, err := c.Query("SELECT token,size,pixels FROM task_files WHERE record=?", id)
	if err != nil {
		return err
	}
	count := len(uploads)
	var size, pixels int64
	for _, r := range rows {
		token := r["token"].(string)
		switch refs[token] {
		case 0:
			if err := c.Exec("DELETE FROM task_files WHERE record=? AND token=?", id, token); err != nil {
				return err
			}
		case 1:
			count++
			size += r["size"].(int64)
			pixels += r["pixels"].(int64)
			delete(refs, token)
		default:
			return Bad("Keep only one marker per attachment.")
		}
	}
	if count > maxTaskFiles {
		return Bad("At most 12 files per task.")
	}
	for _, u := range uploads {
		if refs[u.Token] != 1 {
			return Bad("Each upload needs its own new description reference.")
		}
		delete(refs, u.Token)
		size += int64(u.size)
		pixels += int64(u.pixels)
	}
	if size > maxTaskBytes || pixels > maxTaskPixels {
		return Bad("Attachments must fit within 1 MiB and 12 megapixels per task.")
	}
	// A pre-feature description may contain literal marker syntax. Preserve
	// those occurrences but never accept a new dangling or copied reference.
	if len(refs) > 0 {
		for _, m := range fileRef.FindAllStringSubmatch(prev.Description, -1) {
			if refs[m[1]] == 1 {
				delete(refs, m[1])
			} else if refs[m[1]] > 1 {
				refs[m[1]]--
			}
		}
		if len(refs) > 0 {
			return Bad("Missing attachment. Reattach the file or remove the reference.")
		}
	}
	for _, u := range uploads {
		if err := c.Exec("INSERT INTO task_files(base,record,token,name,alt,media,size,pixels,data) VALUES(?,?,?,?,?,?,?,?,?)", rec.BaseID, id, u.Token, u.Name, u.Alt, u.media, u.size, u.pixels, u.Data); err != nil {
			return err
		}
	}
	if len(uploads) > 0 {
		return t.checkBaseAssetQuota(c, rec.BaseID, 0)
	}
	return nil
}

// Count all project assets, including those outside the caller's projection.
// The store lock serializes task and document uploads against this limit.
func (t *Tx) checkBaseAssetQuota(c *sqlite.Conn, base string, extra int) error {
	rows, err := c.Query("SELECT COALESCE(SUM(size),0) AS total FROM task_files WHERE base=?", base)
	if err != nil {
		return err
	}
	total := rows[0]["total"].(int64) + int64(extra)
	for _, r := range sharedList(t.unrestricted(), base, "assetRevision", "") {
		var v struct{ Size int64 }
		if err := json.Unmarshal(r.Payload, &v); err != nil {
			return err
		}
		total += v.Size
	}
	if total > SharedMaxBaseAssetBytes {
		return Bad("Base asset quota exceeded.")
	}
	return nil
}

// Only resolve files through the caller's projected record.
func (t *Tx) readTaskFiles(a *TaskRead, description string, out map[string]any) error {
	if !fileRef.MatchString(description) {
		if a.File != "" {
			return Missing()
		}
		return nil
	}
	return t.store.db.With(func(c *sqlite.Conn) error {
		rows, err := c.Query("SELECT token,name,alt,media,size,pixels FROM task_files WHERE record=?", a.ID)
		if err != nil {
			return err
		}
		// Never expose orphaned metadata if older software edited a record.
		visible := rows[:0]
		for _, row := range rows {
			if strings.Contains(description, "[[asset:"+row["token"].(string)+"]]") {
				visible = append(visible, row)
			}
		}
		rows = visible
		sort.Slice(rows, func(i, j int) bool {
			return strings.Index(description, "[[asset:"+rows[i]["token"].(string)+"]]") < strings.Index(description, "[[asset:"+rows[j]["token"].(string)+"]]")
		})
		out["files"] = rows
		if a.File == "" {
			return nil
		}
		if !strings.Contains(description, "[[asset:"+a.File+"]]") {
			return Missing()
		}
		data, err := c.Query("SELECT data FROM task_files WHERE record=? AND token=?", a.ID, a.File)
		if err != nil {
			return err
		}
		if len(data) != 1 {
			return Missing()
		}
		out["data"] = data[0]["data"]
		return nil
	})
}

// Preserve Record's field projection without losing sibling upload fields.
func (s TaskSave) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal(s.Record)
	if err != nil || len(s.Uploads) == 0 {
		return raw, err
	}
	var obj map[string]json.RawMessage
	if err = json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	obj["uploads"], err = json.Marshal(s.Uploads)
	if err != nil {
		return nil, err
	}
	return json.Marshal(obj)
}
