package guild

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cogniloom/dayguild/internal/core"
)

// Check the selected thread and all its exchanges on the same /guild/me
// snapshot. Runner IDs and access stamps must never reach the browser.
func selectedChat(t *testing.T, a *testMember, jobs ...any) string {
	t.Helper()
	me := a.call("/guild/me", "", "", 200)
	var id string
	for _, item := range me["threads"].([]any) {
		thread := item.(map[string]any)
		if thread["active"] == true {
			if id != "" {
				t.Fatal("multiple selected chats")
			}
			id = thread["id"].(string)
		}
	}
	if strings.Contains(fmt.Sprint(me), "private-runner-") || strings.Contains(fmt.Sprint(me), "AccessStamp") {
		t.Fatal("exposed internal thread data")
	}
	for _, job := range jobs {
		matched := false
		for _, item := range me["jobs"].([]any) {
			if row := item.(map[string]any); row["id"] == job {
				matched = id != "" && row["conversationId"] == id
			}
		}
		if !matched {
			t.Fatal("message missing from selected chat")
		}
	}
	return id
}

func TestGatewayDawnChatContinuity(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	a := memberFixture(t, s, "a", "")
	token := a.link()
	claim := func() map[string]any { return a.call("/guild/worker/claim", `{"mode":"byos"}`, token, 200) }
	const chat = "/guild/chat"
	const thread = "/guild/thread"
	const newChat = `{"action":"new"}`
	receipt := a.call(chat, `{"text":"Create project called Atlas","conversationId":""}`, "", 200)["jobId"]
	id := selectedChat(t, a, receipt)
	a.call(chat, `{"text":"Wrong tab","conversationId":""}`, "", 409)
	first := a.call(chat, fmt.Sprintf(`{"text":"How is it going?","conversationId":%q}`, id), "", 200)["jobId"]
	second := a.call(chat, `{"text":"Any other news?"}`, "", 200)["jobId"]
	a.call(thread, newChat, "", 400)
	if selectedChat(t, a, receipt, first, second) != id {
		t.Fatal("queue split the chat")
	}
	turn := claim()
	if turn["id"] != first || turn["threadId"] != "" || turn["prompt"] != "How is it going?" || turn["chatMcpToken"] != nil {
		t.Fatal("wrong first turn")
	}
	a.event(turn, token, `"type":"result","threadId":"private-runner-1","text":"Earlier message"`, 200)
	turn = claim()
	if turn["id"] != second || turn["threadId"] != "private-runner-1" {
		t.Fatal("did not resume runner")
	}
	a.event(turn, token, `"type":"result","text":"A follow-up"`, 200)
	if selectedChat(t, a, receipt, first, second) != id {
		t.Fatal("runner split the chat")
	}
	a.call(thread, newChat, "", 200)
	if selectedChat(t, a) != "" {
		t.Fatal("new retained selection")
	}
	other := a.call(chat, `{"text":"Change topic","conversationId":""}`, "", 200)["jobId"]
	turn = claim()
	if turn["threadId"] != "" || turn["prompt"] != "Change topic" {
		t.Fatal("reused old receipt or runner")
	}
	a.event(turn, token, `"type":"result","threadId":"private-runner-2","text":"Other topic"`, 200)
	if selectedChat(t, a, other) == id {
		t.Fatal("reused old chat")
	}
	a.call(thread, fmt.Sprintf(`{"action":"resume","id":%q}`, id), "", 200)
	a.call(chat, `{"text":"Wait for resume"}`, "", 409)
	a.call(chat, `{"text":"Create project called Wrong"}`, "", 409)
	op := claim()
	if op["threadId"] != "private-runner-1" {
		t.Fatal("incorrect resume target")
	}
	a.event(op, token, `"type":"thread","threadId":"private-runner-1"`, 200)
	if selectedChat(t, a, receipt, first, second) != id {
		t.Fatal("missing earlier exchanges")
	}
}

func TestGatewayDawnHostedConversationHistory(t *testing.T) {
	s := fixtureGateway(t, t.TempDir())
	defer s.Close()
	s.c.HostToken = core.Secret()
	a := memberFixture(t, s, "a", "")
	claim := func() map[string]any { return a.call("/guild/host/claim", "{}", s.c.HostToken, 200) }
	a.call("/guild/pair", `{"mode":"byok","apiKey":"test-only-secret-key"}`, "", 200)
	login := claim()
	a.event(login, login["workerToken"].(string), `"type":"status","connected":true`, 200)
	ask := func(message, answer string) string {
		t.Helper()
		job := a.call("/guild/chat", fmt.Sprintf(`{"text":%q}`, message), "", 200)["jobId"]
		turn := claim()
		if turn["id"] != job || turn["threadId"] != "" {
			t.Fatal("unexpected hosted turn")
		}
		a.event(turn, turn["workerToken"].(string), fmt.Sprintf(`"type":"result","text":%q`, answer), 200)
		return turn["prompt"].(string)
	}
	ask("First topic", "First answer")
	id := selectedChat(t, a)
	if id == "" {
		t.Fatal("missing first chat")
	}
	a.call("/guild/thread", `{"action":"new"}`, "", 200)
	if strings.Contains(ask("Second topic", "Second answer"), "First answer") {
		t.Fatal("leaked old conversation")
	}
	a.call("/guild/thread", fmt.Sprintf(`{"action":"resume","id":%q}`, id), "", 200)
	prompt := ask("Follow up", "Complete")
	if !strings.Contains(prompt, "First answer") || strings.Contains(prompt, "Second answer") {
		t.Fatal("incorrect conversation history")
	}
}
