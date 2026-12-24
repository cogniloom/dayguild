package main

import (
	"strings"
	"testing"
)

func TestLoginCommand(t *testing.T) {
	self := `C:\Users\Me\Tools & Apps\Dayguild Connect.exe`
	cmd, err := loginCommand(self)
	if err != nil || cmd != `"C:\Users\Me\Tools & Apps\Dayguild Connect.exe" login` {
		t.Fatal(cmd, err)
	}
	for _, path := range []string{"relative.exe", self + "\n", self + `" connect`, self + strings.Repeat("x", 260)} {
		if _, err := loginCommand(path); err == nil {
			t.Error("accepted invalid path")
		}
	}
}
