package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func configFixture(t *testing.T) (*Service, *Base) {
	t.Helper()
	s, b := setup(t)
	s.SecurityKey = make([]byte, 32)
	return s, b
}
func configSave(t *testing.T, s *Service, p Principal, op string, a SharedWriteInput) SharedView {
	t.Helper()
	v, e := s.agentConfigCommand(p, op, mustJSON(a), nil)
	if e != nil {
		t.Fatal(e)
	}
	return v.(SharedView)
}
func connPayload(enabled bool) json.RawMessage {
	return mustJSON(agentConnectionConfig{Name: "Provider", Adapter: "http", Endpoint: "https://provider.example/execute?private=key", Enabled: enabled, RetentionPolicy: "unknown"})
}
func TestAgentConfigSecretPreservedAndRedacted(t *testing.T) {
	s, b := configFixture(t)
	a := SharedWriteInput{BaseID: b.ID, Payload: connPayload(true), Content: "private-token"}
	v := configSave(t, s, admin, "agentConnections.save", a)
	a.ID = v.ID
	a.Version = v.Version
	a.Content = ""
	a.Payload = connPayload(false)
	v = configSave(t, s, admin, "agentConnections.save", a)
	if e := s.Store.Read(func(tx *Tx) error {
		i, e := sharedGet(tx, v.ID)
		if e != nil {
			return e
		}
		secret, e := s.sharedContent(i)
		if e != nil {
			return e
		}
		if secret != "private-token" {
			t.Fatal("secret lost")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	for _, op := range []string{"agentConnections.get", "agentConnections.list"} {
		data := mustJSON(SharedGetInput{ID: v.ID})
		if strings.HasSuffix(op, "list") {
			data = mustJSON(SharedListInput{BaseID: b.ID})
		}
		out, e := s.agentConfigCommand(admin, op, data, nil)
		if e != nil {
			t.Fatal(e)
		}
		raw := string(mustJSON(out))
		if strings.Contains(raw, "private-token") || strings.Contains(raw, "private\"") {
			t.Fatal("secret exposed", raw)
		}
	}
	a.Version = 1
	if _, e := s.agentConfigCommand(admin, "agentConnections.save", mustJSON(a), nil); StatusOf(e) != 409 {
		t.Fatal("stale save", e)
	}
}
func TestAgentConfigMemberDiscoveryAndRevocation(t *testing.T) {
	s, b := configFixture(t)
	v := configSave(t, s, admin, "agentConnections.save", SharedWriteInput{BaseID: b.ID, Payload: connPayload(true), Content: "token"})
	configSave(t, s, admin, "agentConnections.save", SharedWriteInput{BaseID: b.ID, Payload: connPayload(false)})
	member := Principal{ID: "member", Role: "editor"}
	out, e := s.agentConfigCommand(member, "agentConnections.list", mustJSON(SharedListInput{BaseID: b.ID}), nil)
	if e != nil {
		t.Fatal(e)
	}
	items := out.(map[string]any)["items"].([]SharedView)
	if len(items) != 1 || items[0].ID != v.ID {
		t.Fatal(items)
	}
	raw := string(mustJSON(items))
	if strings.Contains(raw, "endpoint") || strings.Contains(raw, "token") || strings.Contains(raw, "private=key") || strings.Contains(raw, "/execute") {
		t.Fatal("private config exposed", raw)
	}
	if !strings.Contains(raw, `"origin":"https://provider.example"`) || !strings.Contains(raw, `"retentionPolicy":"unknown"`) {
		t.Fatal("provider disclosure missing", raw)
	}
	if _, e = s.agentConfigCommand(member, "agentConnections.get", mustJSON(SharedGetInput{ID: v.ID}), nil); StatusOf(e) != 403 {
		t.Fatal("member config read", e)
	}
	member.Role = "member"
	if _, e = s.agentConfigCommand(member, "agentConnections.list", mustJSON(SharedListInput{BaseID: b.ID}), nil); StatusOf(e) != 403 {
		t.Fatal("revoked discovery", e)
	}
}
func TestAgentRoleDisableAndStrictFields(t *testing.T) {
	s, b := configFixture(t)
	a := SharedWriteInput{BaseID: b.ID, Payload: json.RawMessage(`{"name":"Writer","allowedCommands":[],"checklist":[],"sources":[]}`), Content: "instructions"}
	v := configSave(t, s, admin, "roles.save", a)
	a.ID = v.ID
	a.Version = v.Version
	a.Content = ""
	a.Payload = json.RawMessage(`{"name":"Writer","enabled":false}`)
	v = configSave(t, s, admin, "roles.save", a)
	var cfg agentRoleConfig
	if e := json.Unmarshal(v.Payload, &cfg); e != nil || cfg.Enabled == nil || *cfg.Enabled {
		t.Fatal("disable not persisted", e)
	}
	a.Version = v.Version
	a.Payload = json.RawMessage(`{"name":"Writer","unexpected":true}`)
	if _, e := s.agentConfigCommand(admin, "roles.save", mustJSON(a), nil); e == nil {
		t.Fatal("unknown role field accepted")
	}
	a.Payload = json.RawMessage(`{"adapter":"http","name":"Provider","enabled":true}`)
	a.ID = ""
	a.Version = 0
	if _, e := s.agentConfigCommand(admin, "agentConnections.save", mustJSON(a), nil); e == nil {
		t.Fatal("missing disclosure accepted")
	}
}
func TestAgentConfigReceiptReplaysOneCreation(t *testing.T) {
	s, b := configFixture(t)
	a := SharedWriteInput{BaseID: b.ID, Payload: connPayload(false), Content: "secret"}
	first := tracked(t, s, admin, "config-once-0001", "agentConnections.save", a)
	second := tracked(t, s, admin, "config-once-0001", "agentConnections.save", a)
	if first.Replayed || !second.Replayed {
		t.Fatal("receipt replay flags", first, second)
	}
	if string(mustJSON(first.Result)) != string(mustJSON(second.Result)) {
		t.Fatal("replay changed result")
	}
	if e := s.Store.Read(func(tx *Tx) error {
		if len(sharedList(tx, b.ID, "agentConnection", "")) != 1 {
			t.Fatal("duplicate configuration")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
