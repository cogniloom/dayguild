package tenancy

import (
	"github.com/cogniloom/dayguild/internal/core"
	"testing"
)

// A party who sees the pre-approval URL must not know the credential delivered
// after another browser authorizes. Target nonce binding alone does not ensure
// this: an attacker can pre-bind the old code then lure the source browser into
// authorizing it. The approval response must carry a fresh one-time code.
func TestWorkspaceSwitchDoesNotUpgradeAnInterceptedCode(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	connect(t, rt, ha, hb)
	old := flowFrom(t, ws(t, rt, "alpha.example.test", "/switch/start", map[string]string{"tenantId": "beta"}, ha, 200))
	attacker := map[string]string{"Origin": "https://beta.example.test"}
	bound := ws(t, rt, "beta.example.test", "/switch/begin", map[string]string{"flow": old}, attacker, 200)
	attacker["Cookie"] = bound.Result().Cookies()[0].String()
	approved := ws(t, rt, "alpha.example.test", "/switch/authorize", map[string]string{"flow": old}, ha, 200)
	ws(t, rt, "beta.example.test", "/switch/finish", map[string]string{"flow": old}, attacker, 400)
	fresh := flowFrom(t, approved)
	if fresh == old {
		t.Fatal("approval reused an intercepted pre-approval code")
	}
	// The legitimate source browser receives fresh, but lacks the attacker's
	// destination nonce, so this attempt also fails closed rather than linking it.
	ws(t, rt, "beta.example.test", "/switch/finish", map[string]string{"flow": fresh}, map[string]string{"Origin": "https://beta.example.test"}, 403)
	ws(t, rt, "alpha.example.test", "/switch/authorize", map[string]string{"flow": old}, ha, 400)
	// A new legitimate same-browser flow remains usable.
	switchTenant(t, rt, ha)
}

func TestWorkspaceConnectionApprovalCannotBePolledByItsInitiator(t *testing.T) {
	rt, _ := openWorkspaces(t)
	defer rt.Close()
	ha := loginTenant(t, rt, "alpha.example.test")
	hb := loginTenant(t, rt, "beta.example.test")
	old := flowFrom(t, ws(t, rt, "alpha.example.test", "/connect/start", map[string]string{"origin": "https://beta.example.test"}, ha, 200))
	approved := ws(t, rt, "beta.example.test", "/connect/approve", map[string]string{"flow": old}, hb, 200)
	// Forwarding one's own start URL to a different browser must not permit
	// polling the original code until that browser completes target approval.
	ws(t, rt, "alpha.example.test", "/connect/finish", map[string]string{"flow": old}, ha, 400)
	if got := len(jsonObject(t, ws(t, rt, "alpha.example.test", "", nil, ha, 200))["workspaces"].([]any)); got != 1 {
		t.Fatal("intercepted code linked accounts")
	}
	fresh := flowFrom(t, approved)
	if fresh == old {
		t.Fatal("connection approval did not rotate the code")
	}
	ws(t, rt, "alpha.example.test", "/connect/finish", map[string]string{"flow": fresh}, loginTenant(t, rt, "alpha.example.test"), 403)
	ws(t, rt, "alpha.example.test", "/connect/finish", map[string]string{"flow": fresh}, ha, 200)
	ws(t, rt, "alpha.example.test", "/connect/finish", map[string]string{"flow": fresh}, ha, 400)
}

func TestHandoffQuotaPreservesOtherUsersAndTenants(t *testing.T) {
	h := newHandoffs()
	for i := 0; i < maxSourceHandoffs; i++ {
		if _, e := h.issue(handoff{Kind: "connect", Source: member{Tenant: "alpha", User: "one"}}); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := h.issue(handoff{Kind: "switch", Source: member{Tenant: "alpha", User: "one"}}); core.StatusOf(e) != 429 {
		t.Fatal("one source exhausted global capacity")
	}
	if _, e := h.issue(handoff{Kind: "connect", Source: member{Tenant: "alpha", User: "two"}}); e != nil {
		t.Fatal("another user lost capacity", e)
	}
	if _, e := h.issue(handoff{Kind: "connect", Source: member{Tenant: "beta", User: "one"}}); e != nil {
		t.Fatal("another tenant lost capacity", e)
	}
}
