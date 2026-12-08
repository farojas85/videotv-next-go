package handlers

import "testing"

func TestUsernameNormalizationAndValidation(t *testing.T) {
	if got := NormalizeUsername("  Admin "); got != "admin" {
		t.Fatalf("expected 'admin', got %q", got)
	}
	valid := []string{"admin", "cristian.figueroa", "user_01", "tv-host"}
	for _, u := range valid {
		if !IsValidUsername(u) {
			t.Fatalf("expected valid username %q", u)
		}
	}
	invalid := []string{"", "ab", "admin@videotv.app", "has space", "user/name"}
	for _, u := range invalid {
		if IsValidUsername(u) {
			t.Fatalf("expected invalid username %q", u)
		}
	}
}

func TestCatalogPermissionsDefaultsAndParsing(t *testing.T) {
	def := DefaultCatalogPermissions()
	if !def.Movies || !def.Series || def.Adult {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	// Empty or NULL JSONB defaults to movies=true, series=true, adult=false
	fromNil := ParseCatalogPermissions(nil)
	if fromNil != def {
		t.Fatalf("expected %+v from nil, got %+v", def, fromNil)
	}

	// Partial JSON must still keep adult=false by default
	fromPartial := ParseCatalogPermissions([]byte(`{"movies":true,"series":false}`))
	if !fromPartial.Movies || fromPartial.Series || fromPartial.Adult {
		t.Fatalf("unexpected partial perms: %+v", fromPartial)
	}

	// Explicitly enabled adult
	fromAdult := ParseCatalogPermissions([]byte(`{"movies":true,"series":true,"adult":true}`))
	if !fromAdult.Adult {
		t.Fatalf("expected adult=true, got %+v", fromAdult)
	}
}

func TestCanProfileAccessMedia(t *testing.T) {
	strPtr := func(s string) *string { return &s }

	defaultPerms := DefaultCatalogPermissions()
	adultEnabled := CatalogPermissions{Movies: true, Series: true, Adult: true}
	moviesOnly := CatalogPermissions{Movies: true, Series: false, Adult: false}

	// 1. Default user cannot access adult content
	if ok, _ := canProfileAccessMedia(defaultPerms, false, true, "Movie", nil); ok {
		t.Fatal("default user should not access adult content")
	}

	// 2. Adult-enabled user CAN access adult content on standard profile
	if ok, msg := canProfileAccessMedia(adultEnabled, false, true, "Movie", nil); !ok {
		t.Fatalf("adult-enabled standard profile should access adult content, got: %s", msg)
	}

	// 3. Kids profile CANNOT access adult content even if account has adult enabled
	if ok, _ := canProfileAccessMedia(adultEnabled, true, true, "Movie", strPtr("G")); ok {
		t.Fatal("kids profile must never access adult content")
	}

	// 4. Series permission check
	if ok, _ := canProfileAccessMedia(moviesOnly, false, false, "Series", strPtr("PG")); ok {
		t.Fatal("user without series permission should not access series")
	}

	// 5. Kids rating check
	if ok, _ := canProfileAccessMedia(defaultPerms, true, false, "Movie", strPtr("TV-MA")); ok {
		t.Fatal("kids profile must not access TV-MA movie")
	}
	if ok, msg := canProfileAccessMedia(defaultPerms, true, false, "Movie", strPtr("G")); !ok {
		t.Fatalf("kids profile should access G movie, got: %s", msg)
	}
}
