package core

import "encoding/json"

const SharedEntityKind = "sharedItem"
const SharedMaxRevisionBytes = 5 << 20
const SharedMaxBaseAssetBytes = 100 << 20

// SharedItem is persisted in the existing entity store. Private is ciphertext;
// Payload must never contain document bodies, prompts, credentials or snapshots.
type SharedItem struct {
	Meta
	BaseID    string          `json:"baseId"`
	Kind      string          `json:"kind"`
	ParentID  string          `json:"parentId,omitempty"`
	RecordID  string          `json:"recordId,omitempty"`
	OwnerID   string          `json:"ownerId,omitempty"`
	CreatedBy string          `json:"createdBy"`
	UpdatedBy string          `json:"updatedBy"`
	Archived  bool            `json:"archived"`
	Key       string          `json:"key,omitempty"`
	Payload   json.RawMessage `json:"payload"`
	Private   string          `json:"private,omitempty"`
}

type SharedSource struct {
	BaseID   string   `json:"baseId"`
	Kind     string   `json:"kind"`
	ID       string   `json:"id"`
	Version  int64    `json:"version"`
	FieldIDs []string `json:"fieldIds,omitempty"`
	Digest   string   `json:"digest"`
}

type SharedWriteInput struct {
	ID       string          `json:"id,omitempty"`
	BaseID   string          `json:"baseId"`
	Version  int64           `json:"version"`
	ParentID string          `json:"parentId,omitempty"`
	RecordID string          `json:"recordId,omitempty"`
	Payload  json.RawMessage `json:"payload"`
	Content  string          `json:"content,omitempty"`
}

type SharedGetInput struct {
	ID string `json:"id"`
}
type SharedListInput struct {
	BaseID   string `json:"baseId"`
	Kind     string `json:"kind,omitempty"`
	ParentID string `json:"parentId,omitempty"`
	Archived bool   `json:"archived,omitempty"`
}

// SharedView is the only wire representation. Content is opt-in and authorized.
type SharedView struct {
	Meta
	BaseID   string          `json:"baseId"`
	Kind     string          `json:"kind"`
	ParentID string          `json:"parentId,omitempty"`
	RecordID string          `json:"recordId,omitempty"`
	OwnerID  string          `json:"ownerId,omitempty"`
	Archived bool            `json:"archived"`
	Payload  json.RawMessage `json:"payload"`
	Content  string          `json:"content,omitempty"`
}

type SharedOperation struct {
	Op    string          `json:"op"`
	Input json.RawMessage `json:"input"`
}
type SharedVersionInput struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}
