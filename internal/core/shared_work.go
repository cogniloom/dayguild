package core

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/integrations"
	"mime"
	"strings"
)

func sharedView(i *SharedItem, content string) SharedView {
	payload := i.Payload
	if i.Kind == "run" {
		var fields map[string]json.RawMessage
		if json.Unmarshal(payload, &fields) == nil && fields != nil {
			delete(fields, "principalProof")
			delete(fields, "initiator")
			payload, _ = json.Marshal(fields)
		} else {
			payload = json.RawMessage(`{}`)
		}
	}
	return SharedView{Meta: i.Meta, BaseID: i.BaseID, Kind: i.Kind, ParentID: i.ParentID, RecordID: i.RecordID, OwnerID: i.OwnerID, Archived: i.Archived, Payload: payload, Content: content}
}

func (s *Service) SharedCommand(p Principal, op string, data json.RawMessage) (any, error) {
	return s.sharedCommand(p, op, data, nil)
}
func (s *Service) sharedCommand(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	parts := strings.Split(op, ".")
	if len(parts) != 2 {
		return nil, Bad("Invalid shared command.")
	}
	kind := map[string]string{"brands": "brand", "assets": "asset", "inbox": "inbox", "todoist": "todoistMapping"}[parts[0]]
	if kind == "" {
		return nil, Bad("Unsupported shared command.")
	}
	action := parts[1]
	var out any
	if action == "list" {
		a, e := input[SharedListInput](data)
		if e != nil {
			return nil, e
		}
		if kind == "asset" && a.Kind != "" {
			if a.Kind != "asset" && a.Kind != "assetRevision" && a.Kind != "comment" && a.Kind != "review" {
				return nil, Bad("Invalid asset kind.")
			}
			kind = a.Kind
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			items := []SharedView{}
			for _, i := range sharedList(t, a.BaseID, kind, a.ParentID) {
				if i.Archived && !a.Archived {
					continue
				}
				items = append(items, sharedView(i, ""))
			}
			out = map[string]any{"items": items}
			return nil
		})
		return out, e
	}
	if action == "get" {
		a, e := input[SharedGetInput](data)
		if e != nil {
			return nil, e
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if i.Kind != kind && !(kind == "asset" && (i.Kind == "assetRevision" || i.Kind == "comment" || i.Kind == "review")) {
				return Missing()
			}
			c, e := s.sharedContent(i)
			out = sharedView(i, c)
			return e
		})
		return out, e
	}
	if kind == "inbox" && (action == "convert" || action == "resolve") {
		return s.sharedInboxCommand(p, action, data, call)
	}
	if action == "archive" {
		a, e := input[SharedVersionInput](data)
		if e != nil {
			return nil, e
		}
		e = s.writeRequest(p, call, &out, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if i.Kind != "asset" {
				return Missing()
			}
			i.Version = a.Version
			i.Archived = true
			i.UpdatedBy = p.ID
			if e = t.put(SharedEntityKind, i); e != nil {
				return e
			}
			out = sharedView(i, "")
			return nil
		})
		return out, e
	}
	if action != "save" && action != "revise" && action != "comment" && action != "review" {
		return nil, Bad("Capability is not enabled.")
	}
	if kind == "inbox" || kind == "todoistMapping" {
		return nil, Bad("Use authenticated intake or the integration service.")
	}
	a, e := input[SharedWriteInput](data)
	if e != nil {
		return nil, e
	}
	// Hosted project files belong in the owner's external storage. Keep old
	// revisions readable and leave the standalone file workflow unchanged.
	if s.Store.guild != nil && kind == "asset" && (len(a.Content) > 100000 || strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Content)), "data:")) {
		return nil, Bad("Hosted assets are text only (100 KB). Use project storage for files.")
	}
	e = s.writeRequest(p, call, &out, func(t *Tx) error {
		if _, e := get[Base](t, "base", a.BaseID); e != nil {
			return e
		}
		i := &SharedItem{Meta: Meta{ID: ID()}, BaseID: a.BaseID, Kind: kind, ParentID: a.ParentID, RecordID: a.RecordID, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Payload: a.Payload}
		if a.RecordID != "" {
			r, e := get[Record](t, "record", a.RecordID)
			if e != nil {
				return e
			}
			if r.BaseID != a.BaseID {
				return Bad("Record base mismatch.")
			}
		}
		if kind == "brand" {
			v, e := input[struct {
				Name          string   `json:"name"`
				Stage         string   `json:"stage"`
				Description   string   `json:"description"`
				LinkedBaseIDs []string `json:"linkedBaseIds"`
			}](a.Payload)
			if e != nil {
				return e
			}
			if strings.TrimSpace(v.Name) == "" {
				return Bad("Brand name required.")
			}
			for _, id := range v.LinkedBaseIDs {
				if _, e = get[Base](t, "base", id); e != nil {
					return e
				}
			}
		}
		if kind == "asset" && action == "save" {
			v, e := input[struct {
				Title             string `json:"title"`
				Kind              string `json:"kind"`
				CurrentRevisionID string `json:"currentRevisionId"`
			}](a.Payload)
			if e != nil {
				return e
			}
			if strings.TrimSpace(v.Title) == "" {
				return Bad("Asset title required.")
			}
			if v.Kind != "document" && v.Kind != "file" && v.Kind != "link" && v.Kind != "result" {
				return Bad("Invalid asset kind.")
			}
			if v.CurrentRevisionID != "" {
				r, e := sharedGet(t, v.CurrentRevisionID)
				if e != nil {
					return e
				}
				if r.Kind != "assetRevision" || r.ParentID != a.ID {
					return Bad("Invalid current revision.")
				}
			}
		}
		if !json.Valid(a.Payload) {
			return Bad("Payload must be JSON.")
		}
		if a.ID != "" {
			old, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if old.Kind != kind || old.BaseID != a.BaseID || old.ParentID != a.ParentID || old.RecordID != a.RecordID {
				return Bad("Immutable scope changed.")
			}
			i = old
			i.Version = a.Version
			i.Payload = a.Payload
			i.UpdatedBy = p.ID
		} else if a.Version != 0 && action == "save" {
			return Conflict()
		}
		if action == "revise" || action == "comment" || action == "review" {
			parent, e := sharedGet(t, a.ParentID)
			if e != nil {
				return e
			}
			if parent.BaseID != a.BaseID {
				return Bad("Parent base mismatch.")
			}
			expected := "assetRevision"
			if action == "revise" {
				expected = "asset"
			}
			if parent.Kind != expected {
				return Bad("Invalid parent kind.")
			}
			if action == "revise" {
				if parent.Version != a.Version {
					return Conflict()
				}
				revisionBytes, mimeType, err := sharedRevisionBytes(a.Content)
				if err != nil {
					return err
				}
				if len(revisionBytes) > SharedMaxRevisionBytes {
					return Bad("Revision exceeds quota.")
				}
				total := 0
				for _, r := range sharedList(t, a.BaseID, "assetRevision", "") {
					var v struct {
						Size int `json:"size"`
					}
					_ = json.Unmarshal(r.Payload, &v)
					total += v.Size
				}
				if total+len(revisionBytes) > SharedMaxBaseAssetBytes {
					return Bad("Base asset quota exceeded.")
				}
				i.Kind = "assetRevision"
				i.Payload, _ = json.Marshal(map[string]any{"digest": fmt.Sprintf("%x", sha256.Sum256(revisionBytes)), "size": len(revisionBytes), "mimeType": mimeType})
				var payload map[string]any
				_ = json.Unmarshal(parent.Payload, &payload)
				if payload == nil {
					payload = map[string]any{}
				}
				payload["currentRevisionId"] = i.ID
				parent.Payload, _ = json.Marshal(payload)
				if e = t.put(SharedEntityKind, parent); e != nil {
					return e
				}
			} else {
				i.Kind = action
				if a.ID != "" {
					return Bad("Collaboration entries are append-only.")
				}
				if action == "comment" {
					v, e := input[struct {
						Mentions []string `json:"mentions"`
					}](a.Payload)
					if e != nil {
						return e
					}
					for _, id := range v.Mentions {
						if _, e = get[User](t, "user", id); e != nil {
							return Bad("Unknown mention.")
						}
						if !t.allowed(Principal{ID: id}, "bases.read", a.BaseID, "") || !t.allowed(Principal{ID: id}, "documents.read", a.BaseID, "") {
							return Bad("Mention is not an authorized member.")
						}
					}
				}
				if action == "review" {
					var v struct {
						Decision   string `json:"decision"`
						RevisionID string `json:"revisionId"`
					}
					if _, e = input[struct {
						Decision   string `json:"decision"`
						RevisionID string `json:"revisionId"`
					}](a.Payload); e != nil {
						return e
					}
					if e = json.Unmarshal(a.Payload, &v); e != nil {
						return e
					}
					if v.Decision != "approve" && v.Decision != "reject" && v.Decision != "changes_requested" {
						return Bad("Invalid review decision.")
					}
					if v.RevisionID != parent.ID {
						return Bad("Review must pin exact revision.")
					}
				}
			}
		}
		if e := s.sharedSeal(i, a.Content); e != nil {
			return e
		}
		if e := t.put(SharedEntityKind, i); e != nil {
			return e
		}
		out = sharedView(i, a.Content)
		return nil
	})
	return out, e
}

// PersistSharedIntake accepts only an envelope already authenticated by the intake boundary.
func (s *Service) PersistSharedIntake(p Principal, baseID, connectionID, nonce string, envelope integrations.IntakeEnvelope) (SharedView, error) {
	var out SharedView
	e := s.Store.WriteAs(p, func(t *Tx) error {
		if _, e := get[Base](t, "base", baseID); e != nil {
			return e
		}
		nonceKey := "intake-nonce/" + connectionID + "/" + nonce
		for _, v := range sharedList(t, baseID, "occurrence", "") {
			if v.Key == nonceKey {
				return Bad("Intake replay.")
			}
		}
		marker := &SharedItem{Meta: Meta{ID: ID()}, BaseID: baseID, Kind: "occurrence", OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Key: nonceKey, Payload: json.RawMessage(`{"source":"intake"}`)}
		if e := t.put(SharedEntityKind, marker); e != nil {
			return e
		}
		key := connectionID + "/" + envelope.ExternalID
		for _, i := range sharedList(t, baseID, "inbox", "") {
			if i.Key == key {
				out = sharedView(i, "")
				return nil
			}
			var v struct {
				Nonce string `json:"nonce"`
			}
			_ = json.Unmarshal(i.Payload, &v)
			if v.Nonce == connectionID+"/"+nonce {
				return Bad("Intake replay.")
			}
		}
		body, e := json.Marshal(envelope)
		if e != nil {
			return e
		}
		if len(body) > SharedMaxRevisionBytes {
			return Bad("Intake exceeds quota.")
		}
		payload, _ := json.Marshal(map[string]any{"source": envelope.Kind, "connectionId": connectionID, "externalId": envelope.ExternalID, "title": envelope.Title, "nonce": connectionID + "/" + nonce, "digest": fmt.Sprintf("%x", sha256.Sum256(body))})
		i := &SharedItem{Meta: Meta{ID: ID()}, BaseID: baseID, Kind: "inbox", OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID, Key: key, Payload: payload}
		if e = s.sharedSeal(i, string(body)); e != nil {
			return e
		}
		if e = t.put(SharedEntityKind, i); e != nil {
			return e
		}
		out = sharedView(i, "")
		return nil
	})
	return out, e
}
func (s *Service) PersistTodoistMapping(p Principal, baseID, recordID, remoteTaskID, outcome string) (SharedView, error) {
	var out SharedView
	if outcome != "uncertain" && outcome != "confirmed" && outcome != "failed" {
		return out, Bad("Invalid mapping outcome.")
	}
	e := s.Store.WriteAs(p, func(t *Tx) error {
		probe, _ := json.Marshal(&SharedItem{BaseID: baseID, Kind: "todoistMapping", RecordID: recordID, OwnerID: p.ID})
		if !t.canEntity(p, SharedEntityKind, probe, true) {
			return Forbidden()
		}

		r, e := get[Record](t, "record", recordID)
		if e != nil {
			return e
		}
		if !t.allowed(p, "records.write", r.BaseID, r.ID) || !t.allowed(p, "records.read", r.BaseID, r.ID) {
			return Forbidden()
		}
		if r.BaseID != baseID {
			return Bad("Record base mismatch.")
		}
		var i *SharedItem
		for _, v := range sharedList(t, baseID, "todoistMapping", "") {
			if v.Key == p.ID+"/"+recordID {
				i = v
				break
			}
		}
		if i == nil {
			if outcome != "uncertain" {
				return Missing()
			}
			i = &SharedItem{Meta: Meta{ID: ID()}, BaseID: baseID, Kind: "todoistMapping", RecordID: recordID, OwnerID: p.ID, CreatedBy: p.ID, Key: p.ID + "/" + recordID}
		} else if outcome == "uncertain" {
			return Conflict()
		}
		if outcome == "confirmed" && strings.TrimSpace(remoteTaskID) == "" {
			return Bad("Confirmed mapping requires remote task ID.")
		}
		i.UpdatedBy = p.ID
		i.Payload, _ = json.Marshal(map[string]any{"recordId": recordID, "remoteTaskId": remoteTaskID, "state": outcome})
		if e = t.put(SharedEntityKind, i); e != nil {
			return e
		}
		out = sharedView(i, "")
		return nil
	})
	return out, e
}

func sharedRevisionBytes(content string) ([]byte, string, error) {
	if !strings.HasPrefix(content, "data:") {
		return []byte(content), "text/plain", nil
	}
	header, body, ok := strings.Cut(content[5:], ",")
	if !ok || !strings.HasSuffix(header, ";base64") {
		return nil, "", Bad("Invalid file data URL.")
	}
	media := strings.TrimSuffix(header, ";base64")
	if _, _, e := mime.ParseMediaType(media); e != nil {
		return nil, "", Bad("Invalid file MIME type.")
	}
	b, e := base64.StdEncoding.DecodeString(body)
	if e != nil {
		return nil, "", Bad("Invalid file base64.")
	}
	return b, media, nil
}

// ReconcileTodoistMapping records a human decision without issuing another remote create.
func (s *Service) ReconcileTodoistMapping(p Principal, id string, version int64, remoteTaskID, outcome string) (SharedView, error) {
	var out SharedView
	if outcome != "confirmed" && outcome != "failed" {
		return out, Bad("Reconciliation requires confirmed or failed outcome.")
	}
	if outcome == "confirmed" && strings.TrimSpace(remoteTaskID) == "" {
		return out, Bad("Confirmed mapping requires remote task ID.")
	}
	e := s.Store.WriteAs(p, func(t *Tx) error {
		i, e := sharedGet(t, id)
		if e != nil {
			return e
		}
		raw, _ := json.Marshal(i)
		if i.Kind != "todoistMapping" || i.OwnerID != p.ID || !t.canEntity(p, SharedEntityKind, raw, true) {
			return Forbidden()
		}
		if i.Version != version {
			return Conflict()
		}
		var v map[string]any
		if e = json.Unmarshal(i.Payload, &v); e != nil {
			return e
		}
		if v["state"] != "uncertain" {
			return Conflict()
		}
		v["state"] = outcome
		v["remoteTaskId"] = remoteTaskID
		i.Payload, _ = json.Marshal(v)
		i.UpdatedBy = p.ID
		if e = t.put(SharedEntityKind, i); e != nil {
			return e
		}
		out = sharedView(i, "")
		return nil
	})
	return out, e
}

type SharedInboxInput struct {
	ID       string          `json:"id"`
	Version  int64           `json:"version"`
	RecordID string          `json:"recordId,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

func (s *Service) sharedInboxCommand(p Principal, action string, data json.RawMessage, call *mutationCall) (any, error) {
	a, e := input[SharedInboxInput](data)
	if e != nil {
		return nil, e
	}
	var out any
	e = s.writeRequest(p, call, &out, func(t *Tx) error {
		i, e := sharedGet(t, a.ID)
		if e != nil {
			return e
		}
		raw, _ := json.Marshal(i)
		if i.Kind != "inbox" {
			return Missing()
		}
		if !t.canEntity(p, SharedEntityKind, raw, true) {
			return Forbidden()
		}
		var metadata map[string]any
		_ = json.Unmarshal(i.Payload, &metadata)
		if metadata == nil {
			metadata = map[string]any{}
		}
		if action == "convert" {
			v, e := input[struct {
				Title      string `json:"title"`
				AddComment bool   `json:"addComment"`
			}](a.Payload)
			if e != nil {
				return e
			}
			if i.RecordID != "" {
				if a.RecordID != "" && a.RecordID != i.RecordID {
					return Conflict()
				}
				out = sharedView(i, "")
				return nil
			}
			if i.Version != a.Version {
				return Conflict()
			}
			var r *Record
			if a.RecordID != "" {
				r, e = get[Record](t, "record", a.RecordID)
				if e != nil {
					return e
				}
			} else {
				title := strings.TrimSpace(v.Title)
				if title == "" {
					title, _ = metadata["title"].(string)
				}
				if title == "" {
					return Bad("Task title required.")
				}
				b, e := get[Base](t, "base", i.BaseID)
				if e != nil {
					return e
				}
				status := ""
				if len(b.Statuses) > 0 {
					status = b.Statuses[0].ID
				}
				r, e = saveRecord(t, &Record{BaseID: i.BaseID, Title: title, Kind: "task", Status: status, Priority: "normal"})
				if e != nil {
					return e
				}
			}
			if r.BaseID != i.BaseID {
				return Bad("Record base mismatch.")
			}
			if !t.canRecord(p, r.ID, true) || !t.canRecord(p, r.ID, false) {
				return Forbidden()
			}
			if v.AddComment {
				body, e := s.sharedContent(i)
				if e != nil {
					return e
				}
				var env integrations.IntakeEnvelope
				if json.Unmarshal([]byte(body), &env) == nil {
					body = env.Body
				}
				if e = t.put("comment", &Comment{RecordID: r.ID, AuthorID: p.ID, Body: "Intake report " + i.ID + "\n\n" + body}); e != nil {
					return e
				}
			}
			i.RecordID = r.ID
			metadata["recordId"] = r.ID
			metadata["state"] = "investigating"
			i.Payload, _ = json.Marshal(metadata)
			i.UpdatedBy = p.ID
			if e = t.put(SharedEntityKind, i); e != nil {
				return e
			}
			out = sharedView(i, "")
			return nil
		}
		v, e := input[struct {
			Evidence      string `json:"evidence"`
			RecoveryCheck string `json:"recoveryCheck"`
		}](a.Payload)
		if e != nil {
			return e
		}
		if strings.TrimSpace(v.Evidence) == "" || strings.TrimSpace(v.RecoveryCheck) == "" {
			return Bad("Evidence and recovery check required.")
		}
		if len(v.Evidence)+len(v.RecoveryCheck) > SharedMaxRevisionBytes {
			return Bad("Resolution exceeds quota.")
		}
		if i.Version != a.Version {
			return Conflict()
		}
		if a.RecordID == "" || i.RecordID != a.RecordID {
			return Bad("Linked record required.")
		}
		if !t.canRecord(p, a.RecordID, true) || !t.canRecord(p, a.RecordID, false) {
			return Forbidden()
		}
		for _, item := range sharedList(t, i.BaseID, "inbox", "") {
			if item.RecordID != a.RecordID {
				continue
			}
			raw, _ := json.Marshal(item)
			if !t.canEntity(p, SharedEntityKind, raw, true) {
				return Forbidden()
			}
			content, e := s.sharedContent(item)
			if e != nil {
				return e
			}
			var body map[string]any
			if json.Unmarshal([]byte(content), &body) != nil {
				body = map[string]any{"source": content}
			}
			body["resolution"] = map[string]string{"evidence": v.Evidence, "recoveryCheck": v.RecoveryCheck}
			sealed, _ := json.Marshal(body)
			if e = s.sharedSeal(item, string(sealed)); e != nil {
				return e
			}
			var m map[string]any
			_ = json.Unmarshal(item.Payload, &m)
			m["state"] = "resolved"
			item.Payload, _ = json.Marshal(m)
			item.UpdatedBy = p.ID
			if e = t.put(SharedEntityKind, item); e != nil {
				return e
			}
			if item.ID == i.ID {
				out = sharedView(item, "")
			}
		}
		return nil
	})
	return out, e
}
