package main

import (
	"os"
	"strings"
	"testing"
)

func TestLocalKeys(t *testing.T) {
	for i, name := range []string{"STRATA_DB_KEY", "STRATA_GITHUB_DB_KEY", "STRATA_INTEGRATION_KEY"} {
		t.Setenv(name, strings.Repeat([]string{"01", "02", "03"}[i], 32))
	}
	a, b, err := localKeys()
	if err != nil || len(a) != 32 || len(b) != 32 || a[0] != 1 || b[0] != 2 {
		t.Fatal("valid keys rejected or reordered")
	}
	for _, bad := range []string{"", "wrong", strings.Repeat("00", 32), strings.Repeat("01", 32), strings.Repeat("03", 32)} {
		t.Setenv("STRATA_GITHUB_DB_KEY", bad)
		if _, _, err := localKeys(); err == nil {
			t.Fatal("accepted invalid or reused key")
		}
	}
	os.Unsetenv("STRATA_GITHUB_DB_KEY")
	if _, _, err := localKeys(); err == nil {
		t.Fatal("accepted missing key")
	}
	os.Unsetenv("STRATA_DB_KEY")
	if a, b, err := localKeys(); err != nil || a != nil || b != nil {
		t.Fatal("legacy configuration unavailable")
	}
}
