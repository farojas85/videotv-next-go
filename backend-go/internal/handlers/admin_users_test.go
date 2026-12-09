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

func TestMaxProfilesValidationAndNormalization(t *testing.T) {
	if DefaultMaxProfiles != 1 {
		t.Fatalf("expected DefaultMaxProfiles=1, got %d", DefaultMaxProfiles)
	}
	for _, valid := range []int{1, 2, 3, 4, 5} {
		if !IsValidMaxProfiles(valid) {
			t.Fatalf("expected %d to be valid", valid)
		}
		if got := NormalizeMaxProfiles(valid); got != valid {
			t.Fatalf("expected NormalizeMaxProfiles(%d)=%d, got %d", valid, valid, got)
		}
	}
	for _, invalid := range []int{-5, 0, 6, 10} {
		if IsValidMaxProfiles(invalid) {
			t.Fatalf("expected %d to be invalid", invalid)
		}
	}
	if got := NormalizeMaxProfiles(0); got != 1 {
		t.Fatalf("expected NormalizeMaxProfiles(0)=1, got %d", got)
	}
	if got := NormalizeMaxProfiles(9); got != 5 {
		t.Fatalf("expected NormalizeMaxProfiles(9)=5, got %d", got)
	}
}

func TestFilterAllowedProfilesAndEvaluation(t *testing.T) {
	all := []userProfileRow{
		{ID: "p1", Name: "Principal", IsKids: false},
		{ID: "p2", Name: "Kids", IsKids: true},
		{ID: "p3", Name: "Sala", IsKids: false},
		{ID: "p4", Name: "Invitado", IsKids: false},
	}

	// Default account: max=1, allowKids=false -> only p1 allowed
	allowed := filterAllowedProfiles(all, 1, false)
	if len(allowed) != 1 || allowed[0].ID != "p1" {
		t.Fatalf("expected only [p1], got %+v", allowed)
	}
	if _, ok, code, _ := evaluateProfileAccess(all, "p2", 1, false); ok || code != "kids_profile_disabled" {
		t.Fatalf("expected p2 blocked with kids_profile_disabled, got ok=%v code=%q", ok, code)
	}
	if _, ok, code, _ := evaluateProfileAccess(all, "p3", 1, false); ok || code != "profile_limit_exceeded" {
		t.Fatalf("expected p3 blocked with profile_limit_exceeded, got ok=%v code=%q", ok, code)
	}

	// Upgrade to max=2, allowKids=false -> p1 and p3 allowed; p2 (kids) blocked; p4 over limit
	allowed = filterAllowedProfiles(all, 2, false)
	if len(allowed) != 2 || allowed[0].ID != "p1" || allowed[1].ID != "p3" {
		t.Fatalf("expected [p1, p3], got %+v", allowed)
	}
	if _, ok, code, _ := evaluateProfileAccess(all, "p4", 2, false); ok || code != "profile_limit_exceeded" {
		t.Fatalf("expected p4 blocked with profile_limit_exceeded, got ok=%v code=%q", ok, code)
	}

	// Enable kids with max=2 -> p1 and p2 allowed; p3 and p4 over limit
	allowed = filterAllowedProfiles(all, 2, true)
	if len(allowed) != 2 || allowed[0].ID != "p1" || allowed[1].ID != "p2" {
		t.Fatalf("expected [p1, p2], got %+v", allowed)
	}
	if _, ok, _, _ := evaluateProfileAccess(all, "p2", 2, true); !ok {
		t.Fatal("expected p2 allowed when allowKids=true and within limit")
	}
	if _, ok, code, _ := evaluateProfileAccess(all, "p3", 2, true); ok || code != "profile_limit_exceeded" {
		t.Fatalf("expected p3 blocked when max=2 and p1+p2 fill quota, got ok=%v code=%q", ok, code)
	}

	// Max=5, allowKids=true -> all 4 allowed
	allowed = filterAllowedProfiles(all, 5, true)
	if len(allowed) != 4 {
		t.Fatalf("expected all 4 allowed, got %d", len(allowed))
	}

	// Non-existent profile
	if _, ok, code, _ := evaluateProfileAccess(all, "missing", 5, true); ok || code != "profile_not_found" {
		t.Fatalf("expected profile_not_found, got ok=%v code=%q", ok, code)
	}

	// computeActiveProfilesCount checks
	if got := computeActiveProfilesCount(4, 1, 1, false); got != 1 {
		t.Fatalf("expected active=1, got %d", got)
	}
	if got := computeActiveProfilesCount(2, 1, 5, false); got != 1 {
		t.Fatalf("expected active=1 (excluding kids), got %d", got)
	}
	if got := computeActiveProfilesCount(2, 1, 5, true); got != 2 {
		t.Fatalf("expected active=2 (including kids), got %d", got)
	}
}
