package guild

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInsightsSocket(t *testing.T) {
	data := t.TempDir()
	path := filepath.Join(data, "private.sock")
	t.Setenv("DAYGUILD_INSIGHTS_SOCKET", path)
	s := fixtureGateway(t, data)
	defer s.Close()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unexpected socket permissions", err)
	}
	a := memberFixture(t, s, "a", "")
	bob := memberFixture(t, s, "b", "")
	if a.req("/insights", "", "", false).Code != 404 {
		t.Fatal("public insights")
	}
	for step, answer := range []string{"Team", "Build software", "Ship beta", "Initial project", "Analyst", "All tests pass", "confirm"} {
		a.call("/guild/setup", fmt.Sprintf(`{"step":%d,"answer":%q}`, step, answer), "", 200)
	}
	s.refreshInventory()
	rows := s.insights.snapshot.Load().guilds[a.p.TenantID]
	if len(rows) == 0 {
		t.Fatal("no projects")
	}
	base := rows[0]["id"]
	a.call("/api/v1/commands/records.save?secret=CANARY", fmt.Sprintf(`{"baseId":%q,"title":"CANARY","kind":"task","status":"backlog","priority":"normal"}`, base), "", 200)
	a.req("/api/v1/commands/CANARY", "{}", "", false)
	s.refreshInventory()
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", path)
	}}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := client.Get("http://local/insights")
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || strings.Contains(string(b), "CANARY") {
			t.Fatal("invalid or sensitive response", resp.StatusCode, err)
		}
		var v struct {
			Totals                           sqlite.Row
			Events, Tasks, Projects, Samples []sqlite.Row
		}
		if err = json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		if len(v.Events) >= 9 {
			if v.Totals["users"] != float64(2) || v.Totals["active24h"] != float64(1) || len(v.Tasks) == 0 || len(v.Samples) == 0 || v.Events[1]["project"] != base || v.Events[1]["user"] != a.p.ID || v.Events[1]["action"] != "records.save" {
				t.Fatalf("incomplete attribution %#v %#v", v.Totals, v.Events[1])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(v.Totals)
		}
		time.Sleep(time.Millisecond * 10)
	}
	if err := s.exec("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<502) INSERT INTO usage_events(at,user,action,status,ms) SELECT ?,?,'records.get',200,i FROM n", time.Now().Unix(), bob.p.ID); err != nil {
		t.Fatal(err)
	}
	cursor := 0
	for _, size := range []int{500, 2} {
		resp, err := client.Get(fmt.Sprintf("http://local/activity?user=%s&before=%d", bob.p.ID, cursor))
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Next   int
			Events []sqlite.Row
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil || len(page.Events) != size || (page.Next == 0) != (size == 2) {
			t.Fatal("bad page", err, len(page.Events))
		}
		for _, row := range page.Events {
			if row["user"] != bob.p.ID || (cursor != 0 && row["seq"].(float64) >= float64(cursor)) {
				t.Fatal("mixed accounts or repeated event")
			}
		}
		cursor = page.Next
	}
}
