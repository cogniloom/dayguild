package core

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestGuildTaskEvidence(t *testing.T) {
	s, b := setup(t)
	task := rec(t, s, b, "Prepare materials", 1)
	pre := rec(t, s, b, "Check venue", 1)
	decision := rec(t, s, b, "Pick date", 1)
	other := rec(t, s, b, "unrelated", 1)
	evidence := func() *guildTaskEvidence {
		t.Helper()
		var got *guildTaskEvidence
		if err := s.Store.Read(func(tx *Tx) error {
			got = tx.taskEvidence(admin, task)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if evidence() != nil {
		t.Fatal("unrelated records produced evidence")
	}
	task.Description = "Use tst-003, TST-003, TST-002 and TST-001. Ignore XTST-004 and TST-004a."
	call(t, s, "records.save", task)
	decision.Description = "Decision recorded\nMonday, internal only.\n\nNo publication."
	decision.Kind = "decision"
	call(t, s, "records.save", decision)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for _, d := range []*Dependency{{From: pre.ID, To: task.ID}, {From: task.ID, To: other.ID}, {From: other.ID, To: pre.ID}} {
			if err := tx.put("dependency", d); err != nil {
				return err
			}
		}
		for _, c := range []*Comment{
			{RecordID: task.ID, Body: "oldest"}, {RecordID: task.ID, Body: "first"},
			{RecordID: task.ID, Body: "second"}, {RecordID: task.ID, Body: "third"},
			{RecordID: task.ID, Body: "Dayguild · handed_off\nreceipt"},
			{RecordID: pre.ID, Body: "oldest"}, {RecordID: pre.ID, Body: "Venue checked."},
			{RecordID: pre.ID, Body: "Dayguild · done\nreceipt"}, {RecordID: other.ID, Body: "unrelated"},
		} {
			if err := tx.put("comment", c); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := evidence()
	if got == nil || len(got.Prerequisites) != 1 || got.Prerequisites[0].Key != pre.Key ||
		got.Prerequisites[0].LatestComment != "Venue checked." || got.Prerequisites[0].Title != pre.Title ||
		got.Prerequisites[0].Status != pre.Status || len(got.References) != 1 || got.References[0].Description != decision.Description ||
		strings.Join(got.Comments, ",") != "third,second,first" {
		t.Fatalf("unexpected evidence %s", mustJSON(got))
	}
	before := string(mustJSON(got))
	if before != string(mustJSON(evidence())) || strings.Contains(before, "receipt") || strings.Contains(before, "unrelated") {
		t.Fatalf("unstable or out-of-scope evidence %s", before)
	}
	call(t, s, "comments.create", map[string]string{"recordId": decision.ID, "body": "A later clarification."})
	if next := evidence(); next.References[0].LatestComment != "A later clarification." || before == string(mustJSON(next)) {
		t.Fatal("newly shared evidence did not reach the fingerprint")
	}
}

func TestGuildTaskEvidenceProjection(t *testing.T) {
	s, b := setup(t)
	task := rec(t, s, b, "Assigned", 1)
	secret := rec(t, s, b, "secret issue", 1)
	redacted := rec(t, s, b, "Visible title", 1)
	archived := rec(t, s, b, "secret archived", 1)
	task.Description = "TST-002, TST-003, TST-004, OUT-001"
	redacted.Description = "secret description"
	redacted.Fields = map[string]any{"area": "Operations"}
	archived.Archived = true
	for _, row := range []*Record{task, redacted, archived} {
		call(t, s, "records.save", row)
	}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		policy := defaultAccess()
		policy.Rules = []AccessRule{
			{ID: "deny", Effect: "deny", Actions: []string{"records.read"}, RecordID: secret.ID},
			{ID: "no-comments", Effect: "deny", Actions: []string{"comments.read"}, RecordID: redacted.ID},
		}
		policy.FieldRules = []FieldRule{{ID: "redact", Kind: "record", Field: "description", Effect: "deny", Actions: []string{"read"}, RecordID: redacted.ID}}
		if err := tx.put("access-policy", &policy); err != nil {
			return err
		}
		if err := tx.put("comment", &Comment{RecordID: redacted.ID, Body: "secret comment"}); err != nil {
			return err
		}
		for _, prefix := range []string{"OUT", "PRE", "PAUSE", "ARC"} {
			base := DefaultBase("project", prefix, prefix)
			base.Paused, base.Archived = prefix == "PAUSE", prefix == "ARC"
			if err := tx.put("base", base); err != nil {
				return err
			}
			row := &Record{BaseID: base.ID, Key: prefix + "-001", Title: prefix}
			if err := tx.put("record", row); err != nil {
				return err
			}
			if prefix != "OUT" {
				if err := tx.put("dependency", &Dependency{From: row.ID, To: task.ID}); err != nil {
					return err
				}
			}
		}
		got := tx.taskEvidence(admin, task)
		if got == nil || len(got.Prerequisites) != 1 || got.Prerequisites[0].Key != "PRE-001" ||
			len(got.References) != 1 || got.References[0].Title != redacted.Title || strings.Contains(string(mustJSON(got)), "secret") ||
			strings.Contains(string(mustJSON(got)), "Operations") {
			t.Fatalf("unauthorized or missing evidence %s", mustJSON(got))
		}
		policy.Rules = append(policy.Rules, AccessRule{ID: "deny-main", Effect: "deny", Actions: []string{"records.read"}, RecordID: task.ID})
		if err := tx.put("access-policy", &policy); err != nil {
			return err
		}
		if tx.taskEvidence(admin, task) != nil {
			t.Fatal("evidence leaked after loss of access")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestGuildTaskEvidenceBounds(t *testing.T) {
	s, b := setup(t)
	task := rec(t, s, b, "Assigned", 1)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := 12; i >= 2; i-- {
			key := fmt.Sprintf("TST-%03d", i)
			task.Description += key + " "
			if err := tx.put("record", &Record{BaseID: b.ID, Key: key, Description: strings.Repeat("船", 1000)}); err != nil {
				return err
			}
		}
		if err := tx.put("record", task); err != nil {
			return err
		}
		for i := 0; i < 4; i++ {
			got := tx.taskEvidence(admin, task)
			if got == nil || len(got.References) != 5 || got.References[0].Key != "TST-002" || got.References[4].Key != "TST-006" ||
				utf8.RuneCountInString(got.References[0].Description) != 480 || !strings.HasSuffix(got.References[0].Description, "…") {
				t.Fatal("issue order, truncation or bounds changed")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
