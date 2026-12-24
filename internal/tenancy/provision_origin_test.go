package tenancy

import "testing"

func TestProvisionedOriginsUseBrowserCanonicalPorts(t *testing.T) {
	for _, tc := range []struct {
		scheme string
		port   int
		want   string
	}{
		{"https", 0, "https://delivery.work.example.com"},
		{"https", 443, "https://delivery.work.example.com"},
		{"http", 80, "http://delivery.work.example.com"},
		{"https", 8443, "https://delivery.work.example.com:8443"},
	} {
		p := Provisioning{Scheme: tc.scheme, Port: tc.port, Domain: "work.example.com"}
		if got := p.URL("delivery"); got != tc.want {
			t.Fatalf("got %s, want %s", got, tc.want)
		}
	}
}

func TestProvisioningDomainRejectsTrailingDNSHyphens(t *testing.T) {
	c := Config{Version: 1, Tenants: []Tenant{{ID: "alpha", Name: "Alpha", PublicURL: "https://alpha.example.com"}}, Provisioning: &Provisioning{Domain: "work-.example.com", CreatorTenants: []string{"alpha"}}}
	if _, err := c.normalise("", t.TempDir()); err == nil {
		t.Fatal("invalid DNS label accepted")
	}
}
