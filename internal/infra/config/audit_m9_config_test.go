package config

import (
	"testing"
)

func TestAudit_M9_MediaAllowedCDNPrefixesConfig(t *testing.T) {
	t.Run("accepts valid https prefixes", func(t *testing.T) {
		cfg := validBaseConfig()
		cfg.Media.AllowedCDNPrefixes = []string{"https://cdn.example.com/media/", "https://static.example.org/"}
		if err := Validate(cfg); err != nil {
			t.Fatalf("expected valid CDN prefixes, got %v", err)
		}
	})

	t.Run("rejects unsafe prefixes", func(t *testing.T) {
		bad := []string{
			"http://cdn.example.com/media/",
			"https://user:pass@cdn.example.com/media/",
			"https://*.example.com/media/",
			"https://cdn.example.com/media/../x/",
			"https://cdn.example.com/media/?a=1",
			"https://cdn.example.com/media/#frag",
			"cdn.example.com/media/",
		}
		for _, p := range bad {
			cfg := validBaseConfig()
			cfg.Media.AllowedCDNPrefixes = []string{p}
			if err := Validate(cfg); err == nil {
				t.Errorf("expected prefix %q rejected, got nil", p)
			}
		}
	})

	t.Run("env override MEDIA_ALLOWED_CDN_PREFIXES", func(t *testing.T) {
		t.Setenv("MYSQL_USER", "root")
		t.Setenv("MYSQL_DBNAME", "gorangefeed")
		t.Setenv("MEDIA_ALLOWED_CDN_PREFIXES", "https://cdn1.example.com/videos/, https://cdn2.example.com/covers/")
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if len(cfg.Media.AllowedCDNPrefixes) != 2 {
			t.Fatalf("expected 2 prefixes, got %v", cfg.Media.AllowedCDNPrefixes)
		}
	})
}
