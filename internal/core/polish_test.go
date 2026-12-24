package core

import (
	"errors"
	"fmt"
	"github.com/cogniloom/dayguild/internal/sqlite"
	"math"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestStoreKindIsolationAndTransactionalOverlay(t *testing.T) {
	s, base := setup(t)
	one := rec(t, s, base, "Original", 2)
	sentinel := errors.New("rollback")
	err := s.Store.Write(admin, func(tx *Tx) error {
		updated, err := get[Record](tx, "record", one.ID)
		if err != nil {
			return err
		}
		updated.Title = "Updated inside transaction"
		if err = tx.put("record", updated); err != nil {
			return err
		}
		if err = tx.put("record", &Record{Meta: Meta{ID: "second"}, Title: "Second"}); err != nil {
			return err
		}
		if len(all[Record](tx, "record")) != 2 || len(all[User](tx, "user")) != 1 {
			t.Fatal("overlay or type isolation failed")
		}
		if err = tx.remove("record", one.ID, updated.Version); err != nil {
			return err
		}
		if got := all[Record](tx, "record"); len(got) != 1 || got[0].ID != "second" {
			t.Fatal(got)
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) || detail(t, s, one.ID).Title != "Original" {
		t.Fatal("rollback changed committed state", err)
	}
	if err = s.Store.Write(admin, func(tx *Tx) error { return tx.remove("record", one.ID, one.Version) }); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Read(func(tx *Tx) error {
		if len(all[Record](tx, "record")) != 0 || len(all[User](tx, "user")) != 1 {
			t.Fatal("committed removal corrupted another entity type")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestCorruptRevisionRejected(t *testing.T) {
	for _, value := range []string{"invalid", "-1", "9223372036854775808"} {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "corrupt.db")
			st, err := NewStore(path)
			if err != nil {
				t.Fatal(err)
			}
			st.Close()
			db, err := sqlite.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			err = db.With(func(c *sqlite.Conn) error { return c.Exec("UPDATE metadata SET value=? WHERE key='revision'", value) })
			db.Close()
			if err != nil {
				t.Fatal(err)
			}
			other, err := NewStore(path)
			if err == nil {
				other.Close()
				t.Fatal("corrupt revision accepted")
			}
		})
	}
}

func TestMixedSortValuesFormTotalOrder(t *testing.T) {
	values := []any{nil, -1.0, float64(0), 2, int64(10), 100.0, false, true, "2", "Alpha", "beta", []string{"a"}, math.NaN(), math.Inf(1)}
	for _, a := range values {
		for _, b := range values {
			x, y := makeSortValue(a), makeSortValue(b)
			if x.compare(y) != -y.compare(x) {
				t.Fatalf("asymmetric ordering for %v and %v", a, b)
			}
			for _, c := range values {
				z := makeSortValue(c)
				if x.compare(y) <= 0 && y.compare(z) <= 0 && x.compare(z) > 0 {
					t.Fatalf("non-transitive: %v, %v, %v", a, b, c)
				}
			}
		}
	}
}

func TestMixedQueryPaginationStable(t *testing.T) {
	s, base := setup(t)
	values := []any{"2", 100.0, nil, -1.0, "Alpha", 2.0}
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i, v := range values {
			if err := tx.put("record", &Record{Meta: Meta{ID: fmt.Sprintf("record-%d", i)}, BaseID: base.ID, Key: fmt.Sprintf("TST-%d", i), Title: "Same", Fields: map[string]any{"score": v}}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var want []string
	for i := 0; i < 20; i++ {
		got := []string{}
		for offset := 0; offset < len(values); offset += 2 {
			page := call(t, s, "records.list", Query{BaseID: base.ID, SortBy: "fields.score", Offset: offset, Limit: 2}).(QueryResult)
			for _, r := range page.Records {
				got = append(got, r.ID)
			}
		}
		if i == 0 {
			want = got
		} else if !reflect.DeepEqual(got, want) {
			t.Fatalf("unstable pages: %v / %v", want, got)
		}
		unique := append([]string(nil), got...)
		sort.Strings(unique)
		for j := 1; j < len(unique); j++ {
			if unique[j] == unique[j-1] {
				t.Fatal("duplicated page item")
			}
		}
	}
	expected := []string{"record-2", "record-3", "record-5", "record-1", "record-0", "record-4"}
	if !reflect.DeepEqual(want, expected) {
		t.Fatal(want)
	}
}
