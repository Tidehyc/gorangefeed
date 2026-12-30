package config

import (
	"strings"
	"testing"
	"time"
)

func validDevJWTConfig() JWTConfig {
	return JWTConfig{
		AccessSecret:  "dev_access_secret_key_for_unit_test",
		RefreshSecret: "dev_refresh_secret_key_for_unit_test",
		AccessTTL:     2 * time.Hour,
		RefreshTTL:    7 * 24 * time.Hour,
	}
}

func TestAudit_Validate_JWT(t *testing.T) {
	const (
		defaultAccess  = "gorangefeed_access_default_secret_key"
		defaultRefresh = "gorangefeed_refresh_default_secret_key"
		prodAccess     = "prod-access-secret-key-at-least-32-bytes-long"
		prodRefresh    = "prod-refresh-secret-key-at-least-32-bytes-long"
	)

	tests := []struct {
		name      string
		env       string
		jwt       JWTConfig
		wantErr   bool
		errSubstr string
	}{
		{
			name: "empty access secret",
			env:  "development",
			jwt: JWTConfig{
				AccessSecret:  "",
				RefreshSecret: "some-refresh-secret",
				AccessTTL:     time.Hour,
				RefreshTTL:    24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "access_secret",
		},
		{
			name: "empty refresh secret",
			env:  "development",
			jwt: JWTConfig{
				AccessSecret:  "some-access-secret",
				RefreshSecret: "",
				AccessTTL:     time.Hour,
				RefreshTTL:    24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "refresh_secret",
		},
		{
			name: "access secret equals refresh secret",
			env:  "development",
			jwt: JWTConfig{
				AccessSecret:  "identical-secret-value-1234567890",
				RefreshSecret: "identical-secret-value-1234567890",
				AccessTTL:     time.Hour,
				RefreshTTL:    24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "must differ",
		},
		{
			name: "non-positive access ttl",
			env:  "development",
			jwt: JWTConfig{
				AccessSecret:  "access-secret-value",
				RefreshSecret: "refresh-secret-value",
				AccessTTL:     0,
				RefreshTTL:    24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "access_ttl",
		},
		{
			name: "non-positive refresh ttl",
			env:  "development",
			jwt: JWTConfig{
				AccessSecret:  "access-secret-value",
				RefreshSecret: "refresh-secret-value",
				AccessTTL:     time.Hour,
				RefreshTTL:    -time.Minute,
			},
			wantErr:   true,
			errSubstr: "refresh_ttl",
		},
		{
			name: "development allows distinct default secrets",
			env:  "development",
			jwt: JWTConfig{
				AccessSecret:  defaultAccess,
				RefreshSecret: defaultRefresh,
				AccessTTL:     2 * time.Hour,
				RefreshTTL:    7 * 24 * time.Hour,
			},
			wantErr: false,
		},
		{
			name: "production rejects default access secret",
			env:  "production",
			jwt: JWTConfig{
				AccessSecret:  defaultAccess,
				RefreshSecret: prodRefresh,
				AccessTTL:     2 * time.Hour,
				RefreshTTL:    7 * 24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "default",
		},
		{
			name: "production rejects default refresh secret",
			env:  "production",
			jwt: JWTConfig{
				AccessSecret:  prodAccess,
				RefreshSecret: defaultRefresh,
				AccessTTL:     2 * time.Hour,
				RefreshTTL:    7 * 24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "default",
		},
		{
			name: "production rejects short access secret",
			env:  "production",
			jwt: JWTConfig{
				AccessSecret:  "too-short-access",
				RefreshSecret: prodRefresh,
				AccessTTL:     2 * time.Hour,
				RefreshTTL:    7 * 24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "32",
		},
		{
			name: "production rejects short refresh secret",
			env:  "production",
			jwt: JWTConfig{
				AccessSecret:  prodAccess,
				RefreshSecret: "too-short-refresh",
				AccessTTL:     2 * time.Hour,
				RefreshTTL:    7 * 24 * time.Hour,
			},
			wantErr:   true,
			errSubstr: "32",
		},
		{
			name: "production accepts distinct 32+ byte secrets",
			env:  "production",
			jwt: JWTConfig{
				AccessSecret:  prodAccess,
				RefreshSecret: prodRefresh,
				AccessTTL:     2 * time.Hour,
				RefreshTTL:    7 * 24 * time.Hour,
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validBaseConfig()
			cfg.App.Env = tc.env
			cfg.JWT = tc.jwt
			err := Validate(cfg)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.errSubstr)
				}
				if tc.errSubstr != "" && !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.errSubstr)) {
					t.Fatalf("expected error containing %q, got %q", tc.errSubstr, err.Error())
				}
			} else if err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
		})
	}
}
