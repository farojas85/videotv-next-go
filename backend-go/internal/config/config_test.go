package config

import (
	"strings"
	"testing"
)

func TestConfigValidateRejectsMissingDefaultAndShortSecrets(t *testing.T) {
	cases := []struct {
		name      string
		jwt       string
		stream    string
		allowDev  bool
		wantError bool
	}{
		{"empty jwt", "", "", false, true},
		{"default config jwt", "dev-change-this-jwt-secret-in-production", "", false, true},
		{"default compose jwt", "change-me-in-production", "", false, true},
		{"short jwt", "too-short-secret-123", "", false, true},
		{"valid 32+ char jwt", strings.Repeat("a", 32), "", false, false},
		{"valid jwt with short stream secret", strings.Repeat("a", 32), "short", false, true},
		{"valid jwt and valid stream secret", strings.Repeat("a", 32), strings.Repeat("b", 32), false, false},
		{"short allowed in explicit dev mode", "dev-only", "", true, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{
				JWTSecret:               tc.jwt,
				StreamTokenSecret:       tc.stream,
				AllowInsecureDevSecrets: tc.allowDev,
			}
			err := cfg.Validate()
			if tc.wantError && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !tc.wantError && err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
		})
	}
}

func TestEffectiveStreamSecretDomainSeparation(t *testing.T) {
	jwt := strings.Repeat("k", 40)
	cfgDerived := Config{JWTSecret: jwt}
	derived := cfgDerived.EffectiveStreamSecret()
	if derived == "" || derived == jwt {
		t.Fatalf("expected distinct derived stream secret, got %q", derived)
	}

	cfgSame := Config{JWTSecret: jwt, StreamTokenSecret: jwt}
	if got := cfgSame.EffectiveStreamSecret(); got == jwt {
		t.Fatal("expected domain separation even when STREAM_TOKEN_SECRET matches JWT_SECRET")
	}

	custom := strings.Repeat("s", 40)
	cfgCustom := Config{JWTSecret: jwt, StreamTokenSecret: custom}
	if got := cfgCustom.EffectiveStreamSecret(); got != custom {
		t.Fatalf("expected explicit STREAM_TOKEN_SECRET, got %q", got)
	}
}
