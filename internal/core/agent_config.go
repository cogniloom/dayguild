package core

import (
	"encoding/json"
	"net/url"
	"strings"
)

func (s *Service) agentConfigCommand(p Principal, op string, data json.RawMessage, call *mutationCall) (any, error) {
	parts := strings.Split(op, ".")
	if len(parts) != 2 || (parts[0] != "roles" && parts[0] != "agentConnections") {
		return nil, Bad("Unknown configuration command.")
	}
	kind := "role"
	if parts[0] == "agentConnections" {
		kind = "agentConnection"
		if !p.IsAdmin() && parts[1] != "list" {
			return nil, Forbidden()
		}
	}
	var out any
	if parts[1] == "list" {
		a, e := input[SharedListInput](data)
		if e != nil {
			return nil, e
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			items := []SharedView{}
			if kind == "agentConnection" && !p.IsAdmin() {
				if t.hasFieldRestrictions(p) || !t.allowed(p, "bases.read", a.BaseID, "") || !t.allowed(p, "documents.read", a.BaseID, "") {
					return Forbidden()
				}
				for _, i := range sharedList(t.unrestricted(), a.BaseID, kind, "") {
					if projectPaused(t, i.BaseID) {
						continue
					}
					var cfg struct {
						Name            string `json:"name"`
						Enabled         bool   `json:"enabled"`
						Endpoint        string `json:"endpoint"`
						RetentionPolicy string `json:"retentionPolicy"`
					}
					if json.Unmarshal(i.Payload, &cfg) != nil || !cfg.Enabled {
						continue
					}
					origin := ""
					if u, e := url.Parse(cfg.Endpoint); e == nil && u.Host != "" {
						origin = u.Scheme + "://" + u.Host
					}
					items = append(items, SharedView{Meta: Meta{ID: i.ID}, BaseID: i.BaseID, Kind: i.Kind, Payload: mustRunJSON(map[string]string{"name": cfg.Name, "origin": origin, "retentionPolicy": cfg.RetentionPolicy})})
				}
				out = map[string]any{"items": items}
				return nil
			}
			for _, i := range sharedList(t, a.BaseID, kind, "") {
				if kind == "role" && !agentRoleSourcesAllowed(t, p, i) {
					continue
				}
				items = append(items, sharedView(i, ""))
			}
			out = map[string]any{"items": items}
			return nil
		})
		return out, e
	}
	if parts[1] == "get" {
		a, e := input[SharedGetInput](data)
		if e != nil {
			return nil, e
		}
		e = s.Store.ReadAs(p, func(t *Tx) error {
			i, e := sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if i.Kind != kind {
				return Missing()
			}
			if kind == "role" && !agentRoleSourcesAllowed(t, p, i) {
				return Forbidden()
			}
			c := ""
			if kind == "role" {
				c, e = s.sharedContent(i)
			}
			out = sharedView(i, c)
			return e
		})
		return out, e
	}
	if parts[1] != "save" {
		return nil, Bad("Unknown configuration command.")
	}
	a, e := input[SharedWriteInput](data)
	if e != nil {
		return nil, e
	}
	e = s.writeRequest(p, call, &out, func(t *Tx) error {
		if _, e := get[Base](t, "base", a.BaseID); e != nil {
			return e
		}
		i := &SharedItem{Meta: Meta{ID: ID()}, BaseID: a.BaseID, Kind: kind, OwnerID: p.ID, CreatedBy: p.ID, UpdatedBy: p.ID}
		if a.ID != "" {
			var e error
			i, e = sharedGet(t, a.ID)
			if e != nil {
				return e
			}
			if i.Kind != kind || i.BaseID != a.BaseID {
				return Bad("Immutable configuration scope.")
			}
			if i.Version != a.Version {
				return Conflict()
			}
		} else if a.Version != 0 {
			return Conflict()
		}
		if len(a.Content) > SharedMaxRevisionBytes {
			return Bad("Configuration content exceeds limit.")
		}
		if kind == "agentConnection" {
			cfg, e := input[agentConnectionConfig](a.Payload)
			if e != nil {
				return e
			}
			if strings.TrimSpace(cfg.Name) == "" {
				return Bad("Connection name is required.")
			}
			if cfg.Adapter != "http" && cfg.Adapter != "openai" {
				return Bad("Unsupported adapter.")
			}
			if cfg.Enabled && (strings.TrimSpace(cfg.Endpoint) == "" || strings.TrimSpace(cfg.RetentionPolicy) == "") {
				return Bad("Enabled connections require endpoint and retention policy disclosure.")
			}
		} else {
			cfg, e := input[agentRoleConfig](a.Payload)
			if e != nil {
				return e
			}
			if strings.TrimSpace(cfg.Name) == "" {
				return Bad("Role name is required.")
			}
			for _, src := range cfg.Sources {
				if !agentConfigSourceAllowed(t, p, src) {
					return Forbidden()
				}
			}
		}

		i.Payload = a.Payload
		i.UpdatedBy = p.ID
		if a.Content != "" || i.Private == "" {
			if e := s.sharedSeal(i, a.Content); e != nil {
				return e
			}
		}
		if e := t.put(SharedEntityKind, i); e != nil {
			return e
		}
		out = sharedView(i, "")
		return nil
	})
	return out, e
}

type agentConnectionConfig struct {
	Name            string `json:"name"`
	Adapter         string `json:"adapter"`
	Endpoint        string `json:"endpoint"`
	Model           string `json:"model"`
	Enabled         bool   `json:"enabled"`
	RetentionPolicy string `json:"retentionPolicy"`
}
type agentRoleConfig struct {
	Name            string         `json:"name"`
	AllowedCommands []string       `json:"allowedCommands"`
	Checklist       []string       `json:"checklist"`
	Sources         []SharedSource `json:"sources"`
	Enabled         *bool          `json:"enabled,omitempty"`
}

func agentRoleSourcesAllowed(t *Tx, p Principal, i *SharedItem) bool {
	var cfg agentRoleConfig
	if json.Unmarshal(i.Payload, &cfg) != nil {
		return false
	}
	for _, src := range cfg.Sources {
		if !agentConfigSourceAllowed(t, p, src) {
			return false
		}
	}
	return true
}
func agentConfigSourceAllowed(t *Tx, p Principal, src SharedSource) bool {
	raw := t.unrestricted().raw(src.Kind, src.ID)
	var obj struct {
		Meta
		BaseID string `json:"baseId"`
	}
	return len(raw) > 0 && json.Unmarshal(raw, &obj) == nil && obj.BaseID == src.BaseID && obj.Version == src.Version && t.canEntity(p, src.Kind, raw, false)
}
