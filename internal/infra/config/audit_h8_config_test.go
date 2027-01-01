package config

import (
	"testing"
)

func TestAudit_H8_ModerationCreatorPolicyConfig(t *testing.T) {
	t.Run("default empty or pre_review allowed", func(t *testing.T) {
		cfg := validBaseConfig()
		if err := Validate(cfg); err != nil {
			t.Fatalf("expected valid config with empty creator_policy, got %v", err)
		}
		cfg.Moderation.CreatorPolicy = "pre_review"
		if err := Validate(cfg); err != nil {
			t.Fatalf("expected valid pre_review, got %v", err)
		}
	})

	t.Run("post_review allowed", func(t *testing.T) {
		cfg := validBaseConfig()
		cfg.Moderation.CreatorPolicy = "post_review"
		if err := Validate(cfg); err != nil {
			t.Fatalf("expected valid post_review, got %v", err)
		}
	})

	t.Run("invalid policy rejected", func(t *testing.T) {
		cfg := validBaseConfig()
		cfg.Moderation.CreatorPolicy = "skip_all"
		if err := Validate(cfg); err == nil {
			t.Fatalf("expected error for invalid moderation.creator_policy, got nil")
		}
	})

	t.Run("env override MODERATION_CREATOR_POLICY", func(t *testing.T) {
		t.Setenv("MYSQL_USER", "root")
		t.Setenv("MYSQL_DBNAME", "gorangefeed")
		t.Setenv("MODERATION_CREATOR_POLICY", "post_review")
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if cfg.Moderation.CreatorPolicy != "post_review" {
			t.Fatalf("got %q, want %q", cfg.Moderation.CreatorPolicy, "post_review")
		}
	})

	t.Run("default from Load is pre_review", func(t *testing.T) {
		t.Setenv("MYSQL_USER", "root")
		t.Setenv("MYSQL_DBNAME", "gorangefeed")
		t.Setenv("MODERATION_CREATOR_POLICY", "")
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		if cfg.Moderation.CreatorPolicy != "pre_review" {
			t.Fatalf("got %q, want %q", cfg.Moderation.CreatorPolicy, "pre_review")
		}
	})
}
