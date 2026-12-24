package core

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedCipherBinding(t *testing.T) {
	s := &Service{TenantID: "tenant", SecurityKey: make([]byte, 32)}
	x := &SharedItem{}
	if e := s.sharedSeal(x, "private content"); e != nil {
		t.Fatal(e)
	}
	if got, e := s.sharedContent(x); e != nil || got != "private content" {
		t.Fatalf("%q %v", got, e)
	}
	x.ID = "different"
	if _, e := s.sharedContent(x); e == nil {
		t.Fatal("ciphertext accepted for another ID")
	}
}

func TestSharedPersistenceAndScope(t *testing.T) {
	s, b, other, p, _ := accessFixture(t)
	visible := &SharedItem{BaseID: b.ID, Kind: "brand", CreatedBy: admin.ID, Payload: []byte(`{"name":"visible"}`)}
	hidden := &SharedItem{BaseID: other.ID, Kind: "brand", CreatedBy: admin.ID, Payload: []byte(`{"name":"hidden"}`)}
	if e := s.Store.Write(admin, func(tx *Tx) error {
		if e := tx.put(SharedEntityKind, visible); e != nil {
			return e
		}
		return tx.put(SharedEntityKind, hidden)
	}); e != nil {
		t.Fatal(e)
	}
	if e := s.Store.ReadAs(p, func(tx *Tx) error {
		if len(sharedList(tx, b.ID, "brand", "")) != 1 {
			t.Fatal("visible missing")
		}
		if len(sharedList(tx, other.ID, "brand", "")) != 0 {
			t.Fatal("hidden leaked")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestSharedReopenAndUniqueKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	st, e := NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	x := &SharedItem{BaseID: "base", Kind: "inbox", Key: "same", Payload: []byte(`{}`)}
	e = st.Write(admin, func(tx *Tx) error {
		if e := tx.put("base", &Base{Meta: Meta{ID: "base"}, Name: "Base"}); e != nil {
			return e
		}
		return tx.put(SharedEntityKind, x)
	})
	if e != nil {
		t.Fatal(e)
	}
	e = st.Write(admin, func(tx *Tx) error {
		return tx.put(SharedEntityKind, &SharedItem{BaseID: "base", Kind: "inbox", Key: "same", Payload: []byte(`{}`)})
	})
	if e == nil {
		t.Fatal("duplicate accepted")
	}
	if e = st.Close(); e != nil {
		t.Fatal(e)
	}
	st, e = NewStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	if e = st.Read(func(tx *Tx) error {
		got, e := sharedGet(tx, x.ID)
		if e != nil {
			return e
		}
		if got.Key != "same" {
			t.Fatal("key lost")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestSharedReceiptAtomicReplay(t *testing.T) {
	s, b := setup(t)
	call := &mutationCall{keyHash: "shared-key", fingerprint: "same", operation: "agentRuns.start"}
	var result any
	writes := 0
	mutate := func(tx *Tx) error {
		writes++
		x := &SharedItem{BaseID: b.ID, Kind: "run", Payload: []byte(`{"secret":"must not replay"}`)}
		if e := tx.put(SharedEntityKind, x); e != nil {
			return e
		}
		result = sharedView(x, "")
		return nil
	}
	if e := s.writeRequest(admin, call, &result, mutate); e != nil {
		t.Fatal(e)
	}
	if e := s.writeRequest(admin, call, &result, mutate); e != nil {
		t.Fatal(e)
	}
	if writes != 1 || !call.replayed {
		t.Fatalf("writes=%d replay=%v", writes, call.replayed)
	}
	changed := &mutationCall{keyHash: "shared-key", fingerprint: "different", operation: "agentRuns.start"}
	if e := s.writeRequest(admin, changed, &result, mutate); StatusOf(e) != 409 {
		t.Fatalf("changed request: %v", e)
	}
	viewer := admin
	viewer.Role = "viewer"
	if e := s.writeRequest(viewer, call, &result, mutate); e == nil {
		t.Fatal("revoked authority replayed")
	}
	raw := mustJSON(result)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "private") {
		t.Fatalf("unsafe replay %s", raw)
	}
}
