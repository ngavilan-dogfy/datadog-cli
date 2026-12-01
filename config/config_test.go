package config

import (
	"strings"
	"testing"
)

func TestKeyMasking(t *testing.T) {
	p := &Profile{APIKey: "abcdefgh12345678", AppKey: "zyxwvuts87654321"}
	got, err := p.Get("api_key")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "abcdefgh") || got != "****5678" {
		t.Errorf("api_key not masked like Datadog shows keys (last 4): %q", got)
	}
}

func TestSetGetRoundtrip(t *testing.T) {
	p := &Profile{}
	if err := p.Set("site", "datadoghq.eu"); err != nil {
		t.Fatal(err)
	}
	got, _ := p.Get("site")
	if got != "datadoghq.eu" {
		t.Errorf("got %q", got)
	}
	if err := p.Set("bogus", "x"); err == nil {
		t.Error("expected error for unknown key")
	}
}

func TestURLsForSites(t *testing.T) {
	cases := []struct{ site, api, app string }{
		{"", "https://api.datadoghq.com", "https://app.datadoghq.com"},
		{"datadoghq.eu", "https://api.datadoghq.eu", "https://app.datadoghq.eu"},
		{"us3.datadoghq.com", "https://api.us3.datadoghq.com", "https://us3.datadoghq.com"},
	}
	for _, c := range cases {
		p := &Profile{Site: c.site}
		if p.APIURL() != c.api {
			t.Errorf("site %q: APIURL %q, want %q", c.site, p.APIURL(), c.api)
		}
		if p.AppURL() != c.app {
			t.Errorf("site %q: AppURL %q, want %q", c.site, p.AppURL(), c.app)
		}
	}
}

func TestParseSite(t *testing.T) {
	cases := map[string]string{
		"datadoghq.eu": "datadoghq.eu", "EU": "datadoghq.eu", "us5": "us5.datadoghq.com",
		"https://app.datadoghq.eu/dashboard/abc-123/x?from_ts=1": "datadoghq.eu",
		"https://us5.datadoghq.com/monitors/manage":              "us5.datadoghq.com",
		"acme.datadoghq.eu":                       "datadoghq.eu",
		"https://acme.us3.datadoghq.com/apm/home": "us3.datadoghq.com",
		"app.datadoghq.com":                       "datadoghq.com",
		"api.ap1.datadoghq.com":                   "ap1.datadoghq.com",
		"https://app.ddog-gov.com/logs":           "ddog-gov.com",
	}
	for in, want := range cases {
		if got, ok := ParseSite(in); !ok || got != want {
			t.Errorf("ParseSite(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "example.com", "https://grafana.acme.io"} {
		if got, ok := ParseSite(bad); ok {
			t.Errorf("ParseSite(%q) = %q, want no match", bad, got)
		}
	}
	if Mask("abcd") != "****" || Mask("0123456789abcdef") != "****cdef" {
		t.Error("Mask")
	}
}

func TestValidateProfileNameAndOverride(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../evil", "a/b", "bad name"} {
		if err := ValidateProfileName(bad); err == nil {
			t.Errorf("ValidateProfileName(%q) = nil, want error", bad)
		}
	}

	t.Setenv("HOME", t.TempDir())
	if err := Save(&Profile{Name: "default", APIKey: "a", AppKey: "b", Site: "datadoghq.com"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(&Profile{Name: "staging", APIKey: "c", AppKey: "d", Site: "datadoghq.eu"}); err != nil {
		t.Fatal(err)
	}
	if err := SetActive("default"); err != nil {
		t.Fatal(err)
	}

	t.Setenv("DD_PROFILE", "staging")
	if got := ActiveName(); got != "staging" {
		t.Fatalf("ActiveName() with DD_PROFILE = %q, want staging", got)
	}
	if err := Delete("default"); err == nil {
		t.Fatal("expected error deleting persisted active profile")
	}

	SetOverrideProfile("default")
	defer SetOverrideProfile("")
	if got := ActiveName(); got != "default" {
		t.Fatalf("ActiveName() with override = %q, want default", got)
	}
}

func TestLoadActiveNormalizesDDSiteAndSetValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := Save(&Profile{Name: "default", APIKey: "a", AppKey: "b", Site: "datadoghq.com"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DD_SITE", "eu")
	got, err := LoadActive()
	if err != nil {
		t.Fatal(err)
	}
	if got.Site != "datadoghq.eu" {
		t.Fatalf("DD_SITE=eu normalized to %q, want datadoghq.eu", got.Site)
	}

	p := &Profile{}
	if err := p.Set("site", "us5"); err != nil || p.Site != "us5.datadoghq.com" {
		t.Fatalf("Set(site, us5) = %v, %q", err, p.Site)
	}
	if err := p.Set("read_only", "true"); err != nil || !p.ReadOnly {
		t.Fatalf("Set(read_only, true) = %v, %v", err, p.ReadOnly)
	}
	if err := p.Set("max_results", "abc"); err == nil {
		t.Error("expected error for invalid max_results")
	}
	if err := p.Set("max_results", "0"); err == nil {
		t.Error("expected error for zero max_results")
	}
}
