package guild

import (
	"net/http/httptest"
	"testing"
)

func TestEngineVersionRequiresPersonalInstallation(t *testing.T) {
	r := httptest.NewRequest("POST", "/guild/worker/claim", nil)
	const key = "X-Dayguild-Codex-Version"
	r.Header.Set(key, "0.180.0")
	if claimOptions(r, "byos").CodexVersion != "" {
		t.Fatal("unattributed version")
	}
	r.Header.Set("X-Dayguild-Installation", "a0ee98046cf042e6bdf6c855bbcaa1bc")
	if claimOptions(r, "byos").CodexVersion != "0.180.0" || claimOptions(r, "host").CodexVersion != "" {
		t.Fatal("wrong installation scope")
	}
	r.Header.Add(key, "0.179.0")
	if claimOptions(r, "byos").CodexVersion != "" {
		t.Fatal("ambiguous report")
	}
	r.Header.Set(key, "Codex on some host")
	if claimOptions(r, "byos").CodexVersion != "" {
		t.Fatal("invalid version")
	}
}
