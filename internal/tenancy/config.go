// Package tenancy isolates workspaces by an operator-controlled origin and an
// independent database/key pair. It does not trust X-Tenant or forwarded headers.
package tenancy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

type Tenant struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	PublicURL         string `json:"publicUrl"`
	AdminEmail        string `json:"adminEmail"`
	AdminName         string `json:"adminName"`
	AdminPasswordFile string `json:"adminPasswordFile"`
	RunnerTokenFile   string `json:"runnerTokenFile"`
	WebhookSecretFile string `json:"webhookSecretFile"`
	LegacyData        bool   `json:"legacyData"`
	DataDir           string `json:"-"`
}
type Provisioning struct {
	Domain         string   `json:"domain"`
	Scheme         string   `json:"scheme,omitempty"`
	Port           int      `json:"port,omitempty"`
	CreatorTenants []string `json:"creatorTenants"`
	MaxTenants     int      `json:"maxTenants,omitempty"`
}
type Config struct {
	Provisioning *Provisioning `json:"provisioning,omitempty"`
	DataRoot     string        `json:"-"`
	Version      int           `json:"version"`
	Tenants      []Tenant      `json:"tenants"`
}

var slug = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)

func Load(path, data string) (Config, error) {
	var c Config
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return c, fmt.Errorf("tenant manifest exceeds 1 MiB or could not be read")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if e = decoder.Decode(&c); e != nil {
		return c, fmt.Errorf("invalid tenant manifest: %w", e)
	}
	if e = decoder.Decode(new(any)); e != io.EOF {
		return c, fmt.Errorf("tenant manifest must contain one JSON object")
	}
	return c.normalise(path, data)
}

func (c Config) normalise(path, data string) (Config, error) {
	c.DataRoot = data
	if c.Version != 1 || len(c.Tenants) == 0 || len(c.Tenants) > 128 {
		return c, fmt.Errorf("manifest version 1 supports 1-128 tenants")
	}
	ids, hosts := map[string]bool{}, map[string]bool{}
	for i := range c.Tenants {
		t := &c.Tenants[i]
		if !slug.MatchString(t.ID) || ids[t.ID] || len(t.Name) == 0 || len(t.Name) > 120 {
			return c, fmt.Errorf("invalid or duplicate tenant ID/name")
		}
		ids[t.ID] = true
		u, e := url.Parse(t.PublicURL)
		if e != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" && u.Path != "/" {
			return c, fmt.Errorf("tenant %s requires an absolute origin", t.ID)
		}
		ip := net.ParseIP(u.Hostname())
		loopback := (u.Hostname() == "localhost" || strings.HasSuffix(u.Hostname(), ".localhost")) || ip != nil && ip.IsLoopback()
		if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
			return c, fmt.Errorf("tenant %s requires HTTPS outside loopback", t.ID)
		}
		u.Host = strings.ToLower(u.Host)
		if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
			u.Host = u.Hostname()
			if strings.Contains(u.Host, ":") {
				u.Host = "[" + u.Host + "]"
			}
		}
		u.Path = ""
		t.PublicURL = u.String()
		if hosts[strings.ToLower(u.Hostname())] {
			return c, fmt.Errorf("tenants cannot share a cookie hostname, even on different ports")
		}
		hosts[strings.ToLower(u.Hostname())] = true
		t.DataDir = filepath.Join(data, "tenants", t.ID)
		if t.LegacyData {
			if t.ID != "default" {
				return c, fmt.Errorf("only tenant default can adopt the existing root database")
			}
			t.DataDir = data
		}
		// Resolve configuration-relative secret paths, never request-provided paths.
		for _, p := range []*string{&t.AdminPasswordFile, &t.RunnerTokenFile, &t.WebhookSecretFile} {
			if *p != "" && !filepath.IsAbs(*p) {
				*p = filepath.Join(filepath.Dir(path), *p)
			}
		}
	}
	if p := c.Provisioning; p != nil {
		if p.Scheme == "" {
			p.Scheme = "https"
		}
		if p.MaxTenants == 0 {
			p.MaxTenants = 128
		}
		if p.Domain != strings.ToLower(p.Domain) || p.Domain == "" || strings.ContainsAny(p.Domain, "/:@?# \t\r\n") || strings.HasPrefix(p.Domain, ".") || strings.HasSuffix(p.Domain, ".") || net.ParseIP(p.Domain) != nil || p.Port < 0 || p.Port > 65535 || p.MaxTenants < 1 || p.MaxTenants > 128 || len(p.CreatorTenants) == 0 {
			return c, fmt.Errorf("invalid provisioning domain, port, tenant limit or creator list")
		}
		for _, creator := range p.CreatorTenants {
			if !ids[creator] {
				return c, fmt.Errorf("provisioning creator must be a registered tenant")
			}
		}
		for _, label := range strings.Split(p.Domain, ".") {
			if !slug.MatchString(label) || strings.HasSuffix(label, "-") {
				return c, fmt.Errorf("invalid provisioning DNS label")
			}
		}
		if p.Scheme != "https" && !(p.Scheme == "http" && (p.Domain == "localhost" || strings.HasSuffix(p.Domain, ".localhost"))) {
			return c, fmt.Errorf("tenant provisioning requires HTTPS outside localhost")
		}
	}
	return c, nil
}
func (p *Provisioning) URL(id string) string {
	host := id + "." + p.Domain
	if p.Port != 0 && !(p.Scheme == "https" && p.Port == 443) && !(p.Scheme == "http" && p.Port == 80) {
		host += ":" + strconv.Itoa(p.Port)
	}
	return p.Scheme + "://" + host
}
func Secret(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	f, e := os.Open(path)
	if e != nil {
		return "", fmt.Errorf("cannot read tenant credential file")
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 {
		return "", fmt.Errorf("invalid tenant credential file")
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}
func (c Config) Find(id string) (Tenant, error) {
	for _, t := range c.Tenants {
		if t.ID == id {
			return t, nil
		}
	}
	// Provisioned tenants are durable deployment state, not edits to the
	// operator's read-only bootstrap manifest. Offline backup/restore sees them.
	if c.DataRoot != "" {
		path := filepath.Join(c.DataRoot, "workspace-registry.db")
		if _, e := os.Stat(path); e == nil {
			reg, e := openRegistry(path)
			if e != nil {
				return Tenant{}, e
			}
			defer reg.db.Close()
			tenants, e := reg.managed()
			if e != nil {
				return Tenant{}, e
			}
			for _, t := range tenants {
				if t.ID == id {
					if !slug.MatchString(t.ID) {
						return Tenant{}, fmt.Errorf("invalid managed tenant ID")
					}
					t.DataDir = filepath.Join(c.DataRoot, "tenants", t.ID)
					return t, nil
				}
			}
		}
	}
	return Tenant{}, fmt.Errorf("unknown tenant ID")
}
