package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestWorkspacePromptScopedToLinkedTask(t *testing.T) {
	s, r := hiringFixture(t, false)
	r.Title = "Deploy the tested revision to staging"
	r = call(t, s, "records.save", r).(*Record)
	setHiringDelegation(t, s, true, 0)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	o.Autonomy, o.AgentMCP = true, true
	source := v.Sources[0]
	v.Sources = []WorkspaceSource{{ID: strings.Repeat("c", 64), Label: "other/private"}, source}
	if _, err := s.ReportWorkspaces(admin.ID, "worker", o, v); err != nil {
		t.Fatal(err)
	}
	claim := func(role string, readOnly bool) map[string]any {
		t.Helper()
		j, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
		if err != nil || j == nil || j["kind"] != "task" || readAutonomous(t, s, j["id"].(string)).AutonomyRole != role {
			t.Fatal("wrong task", role, err)
		}
		if (j["reviewOnly"] == true) != readOnly || (j["humanApproval"] == true) == readOnly {
			t.Fatal("changed execution grants", role)
		}
		prompt, instructions := j["prompt"].(string), j["instructions"].(string)
		var data struct{ UntrustedWorkspace map[string]any }
		if json.Unmarshal([]byte(prompt), &data) != nil || len(data.UntrustedWorkspace) != 2 || data.UntrustedWorkspace["label"] != source.Label || data.UntrustedWorkspace["isolated"] != true {
			t.Fatal("missing or overshared managed source", role)
		}
		if strings.Contains(instructions, source.Label) || !strings.Contains(instructions, "untrustedWorkspace") || !strings.Contains(instructions, "read-only") {
			t.Fatal("source label must be data only", role)
		}
		for _, private := range []string{v.Sources[0].Label, v.InstallationID, source.ID} {
			if strings.Contains(prompt+instructions, private) {
				t.Fatal("leaked catalog information", role)
			}
		}
		return j
	}
	author := claim("", false)
	completeAutonomous(t, s, author, "block", releaseRequest)
	review := claim("releaseReview", true)
	completeAutonomous(t, s, review, "complete", fmt.Sprintf(`{"approveDeployment":{"planId":"%s","evidence":"Verified staging target, revision, rollback and CI 4711"}}`, author["id"]))
	release := claim("release", false)
	completeAutonomous(t, s, release, "complete", "Staging deployment receipt, health OK")
	qa := claim("qa", true)
	completeAutonomous(t, s, qa, "block", "Staging health check did not pass")
	claim("dawn", false)
}

func TestWorkspacePromptOmitsUnrelatedSource(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := isolatedWorkspace(t, s, r.BaseID)
	other := parallelProject(t, s, "BBB")
	if _, err := s.GuildAction(admin, "chat", GuildAction{Text: "Hello"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"chat", "task"} {
		opts := o
		opts.Workspaces = false // A linked task is ineligible for this claim.
		j, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", opts)
		if err != nil || j["kind"] != kind || kind == "task" && j["projectId"] != other.BaseID {
			t.Fatal("wrong claim", kind, err)
		}
		if strings.Contains(string(mustJSON(j)), v.Sources[0].Label) || strings.Contains(string(mustJSON(j)), "untrustedWorkspace") {
			t.Fatal("workspace information outside managed assignment", kind)
		}
	}
}

func TestWorkspacePromptSharedFolderUsesExactInstallation(t *testing.T) {
	s, r := queueFixture(t, true)
	o, v := workspaceFixture()
	// The catalog ID is opaque and private to a single installation.
	other, foreign := workspaceFixture()
	other.Installation.ID = strings.Repeat("d", 32)
	foreign.InstallationID, foreign.Sources[0].Label = other.Installation.ID, "other/private"
	if _, err := s.ReportWorkspaces(admin.ID, "worker", other, foreign); err != nil {
		t.Fatal(err)
	}
	v.Sources[0].Label = "local-project"
	if _, err := s.ReportWorkspaces(admin.ID, "worker", o, v); err != nil {
		t.Fatal(err)
	}
	link := WorkspaceLink{ProjectID: r.BaseID, SourceID: v.Sources[0].ID}
	if err := s.LinkWorkspace(admin, v.InstallationID, link, ""); err != nil {
		t.Fatal(err)
	}
	v.Bound = []WorkspaceBinding{{r.BaseID, "managed", link.SourceID}}
	if _, err := s.ReportWorkspaces(admin.ID, "worker", o, v); err != nil {
		t.Fatal(err)
	}
	j, err := s.GuildClaimWithOptions(admin.ID, "worker", "byos", o)
	if err != nil || j == nil {
		t.Fatal("no linked task", err)
	}
	var data struct{ UntrustedWorkspace map[string]any }
	if json.Unmarshal([]byte(j["prompt"].(string)), &data) != nil || data.UntrustedWorkspace["label"] != v.Sources[0].Label || data.UntrustedWorkspace["isolated"] != false {
		t.Fatal("wrong installation or isolation mode")
	}
}
