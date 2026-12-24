package main

import (
	"os"
	"testing"
)

func TestRemberoOrigin(t *testing.T) {
	t.Setenv("LOOMLEDGER_ORIGIN", "https://legacy.example.test")
	t.Setenv("REMBERO_ORIGIN", "https://rembero.com")
	if remberoOrigin() != "https://rembero.com" {
		t.Fatal("configured origin must take precedence")
	}
	t.Setenv("REMBERO_ORIGIN", "")
	if remberoOrigin() != "" {
		t.Fatal("explicitly disabled integration was re-enabled")
	}
	if err := os.Unsetenv("REMBERO_ORIGIN"); err != nil {
		t.Fatal(err)
	}
	if remberoOrigin() != "https://legacy.example.test" {
		t.Fatal("legacy configuration unavailable")
	}
}
