package guild

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGatewayMemoryIsExplicitAndPersonal(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	a.call("/guild/invite", `{"email":"b@example.test"}`, "", 200)
	b := memberFixture(t, s, "b", s.c.Mail.(*messageSink).invites[0])
	token := a.link()
	const previewPath = "/guild/memory-preview"
	const me = "/guild/me"
	const save = "/guild/memory-save"
	const clear = "/guild/memory-clear"
	const note = "scoped design facts"
	code := oauthRandom()
	preview := fmt.Sprintf(`{"code":%q}`, code)
	s.c.Client = &http.Client{Transport: oauthRoundtrip(func(r *http.Request) (*http.Response, error) {
		var body map[string]string
		if r.Method != "POST" || r.URL.String() != oauthLedger+"/dayguild/notes/exchange" || r.Header.Get("Authorization") != "Bearer "+code || r.Header.Get("Cookie") != "" || json.NewDecoder(r.Body).Decode(&body) != nil || body["sub"] != strings.Repeat("a", 32) {
			t.Fatal("wrong note exchange")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"project":"studio","topic":"art","revision":4,"body":"scoped design facts"}`))}, nil
	})}
	a.call(previewPath, preview, "", 403)
	if e := s.auth.Connected(strings.Repeat("a", 32)); e != nil {
		t.Fatal(e)
	}
	data := a.call(previewPath, preview, "", 200)
	if data["body"] != note || data["guildId"] != a.p.TenantID || a.call(me, "", "", 200)["memoryNote"] != nil {
		t.Fatal("preview was not isolated")
	}
	accept := fmt.Sprintf(`{"guildId":%q,"previewId":%q}`, a.p.TenantID, data["previewId"])
	other := memberFixture(t, s, "a", "")
	other.call(save, accept, "", 400)
	b.call(save, accept, "", 400)
	a.call(save, strings.Replace(accept, a.p.TenantID, "wrong", 1), "", 403)
	a.call(save, accept, "", 200)
	a.call(save, accept, "", 400)
	if b.call(me, "", "", 200)["memoryNote"] != nil {
		t.Fatal("note leaked to another member")
	}
	chat := func() map[string]any {
		a.call("/guild/chat", `{"text":"What is next?"}`, "", 200)
		return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200)
	}
	first := chat()
	if !strings.Contains(first["prompt"].(string), note) || strings.Contains(first["instructions"].(string), note) {
		t.Fatal("note should be data")
	}
	a.call(clear, fmt.Sprintf(`{"guildId":%q}`, a.p.TenantID), "", 200)
	a.event(first, token, `"type":"result","text":"Done","threadId":"old-session"`, 200)
	next := chat()
	if strings.Contains(next["prompt"].(string), note) || next["threadId"] != "" {
		t.Fatal("old prompt or thread context retained")
	}
}

func TestGatewayWithoutLedger(t *testing.T) {
	s := fixtureGatewayWithLedger(t, t.TempDir(), "")
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	if a.call("/guild/me", "", "", 200)["ledgerUrl"] != "" {
		t.Fatal("unexpected Ledger origin")
	}
	a.call("/guild/memory-preview", "{}", "", 404)
	body := fmt.Sprintf(`{"guildId":%q}`, a.p.TenantID)
	a.call("/guild/memory-save", body, "", 404)
	a.call("/guild/memory-clear", body, "", 200)
}
