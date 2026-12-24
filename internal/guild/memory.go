package guild

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/cogniloom/dayguild/internal/core"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// A login grant cannot read a note. Rembero issues this separate,
// single-use code only after the user selects a specific revision.
func (s *Server) memoryPreview(w http.ResponseWriter, r *http.Request, p core.Principal) error {
	var body struct{ Code string }
	if err := decodeBody(w, r, &body); err != nil {
		return err
	}
	if !oauthToken.MatchString(body.Code) {
		return core.Bad("Choose a note in Rembero first.")
	}
	if !s.limit("memory/"+p.ID, 6) {
		return busy()
	}
	rows, err := s.rows("SELECT sub FROM accounts a JOIN memory_choice m ON m.account=a.id WHERE a.id=? AND m.choice='connected'", p.ID)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return core.Forbidden()
	}
	msg, _ := json.Marshal(map[string]string{"sub": rows[0]["sub"].(string)})
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", s.c.Ledger+"/dayguild/notes/exchange", bytes.NewReader(msg))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+body.Code)
	req.Header.Set("Content-Type", "application/json")
	client := *s.c.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client.Jar = nil
	response, err := client.Do(req)
	if err != nil {
		return core.Bad("Rembero could not be reached. Choose your note again.")
	}
	defer response.Body.Close()
	unavailable := core.Bad("That note is unavailable or the link has expired. Choose the note again in Rembero.")
	if response.StatusCode != 200 {
		return unavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1+(96<<10)))
	var note core.GuildMemory
	if err != nil || len(data) > 96<<10 || !utf8.Valid(data) || json.Unmarshal(data, &note) != nil || note.Revision <= 0 || len(note.Topic) > 512 || len(note.Project) > 512 || len(note.Body) > 12000 || strings.TrimSpace(note.Topic) == "" || strings.TrimSpace(note.Project) == "" || strings.TrimSpace(note.Body) == "" {
		return unavailable
	}
	key := s.auth.issue("preview", oauthRecord{browser: memoryBinding(p), memory: &note}, 5*time.Minute)
	if key == "" {
		return busy()
	}
	output(w, 200, struct {
		core.GuildMemory
		PreviewID string `json:"previewId"`
		GuildID   string `json:"guildId"`
	}{note, key, p.TenantID})
	return nil
}
func memoryBinding(p core.Principal) string { return p.TenantID + "/" + p.ID + "/" + p.SessionID }
