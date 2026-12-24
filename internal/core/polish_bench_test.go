package core

import (
	"fmt"
	"testing"
)

// Keep the dataset identical across baseline and maintenance builds. These are
// microbenchmarks, not a supported-workspace-size or end-to-end latency claim.
func BenchmarkWorkspaceLookup(b *testing.B) {
	s, base := setup(b)
	if err := s.Store.Write(admin, func(tx *Tx) error {
		for i := 0; i < 10000; i++ {
			r := &Record{Meta: Meta{ID: fmt.Sprintf("record-%06d", i)}, BaseID: base.ID, Key: fmt.Sprintf("TST-%06d", i), Title: fmt.Sprintf("Work item %06d", 10000-i), Kind: "task", Status: "backlog", Priority: "normal", Estimate: float64(i % 16), Position: float64(i)}
			if err := tx.put("record", r); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.Run("UsersAmong10000Records", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if err := s.Store.Read(func(tx *Tx) error {
				if len(all[User](tx, "user")) != 1 {
					b.Fatal("missing user")
				}
				return nil
			}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Sort10000Records", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if err := s.Store.Read(func(tx *Tx) error {
				got, err := query(tx, Query{BaseID: base.ID, SortBy: "title", Limit: 100})
				if err == nil && got.Total != 10000 {
					b.Fatal("incomplete query")
				}
				return err
			}); err != nil {
				b.Fatal(err)
			}
		}
	})
}
