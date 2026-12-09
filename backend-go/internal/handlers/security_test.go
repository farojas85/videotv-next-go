package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"videotv-backend/internal/auth"
	"videotv-backend/internal/config"
	"videotv-backend/internal/transcode"
)

func TestKidsSessionCannotManageProfilesOrAdmin(t *testing.T) {
	api := &API{}
	kidsClaims := &auth.Claims{
		UserID:         "user-1",
		Username:       "parent",
		IsAdmin:        true,
		SessionVersion: 1,
		ProfileID:      "kids-prof-1",
		IsKids:         true,
	}

	t.Run("CreateProfile rejected for Kids token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/profiles", strings.NewReader(`{"name":"Bypass","is_kids":false}`))
		req = req.WithContext(context.WithValue(req.Context(), claimsKey, kidsClaims))
		rec := httptest.NewRecorder()
		api.CreateProfile(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for Kids CreateProfile, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("UpdateProfile rejected for Kids token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/profiles/kids-prof-1", strings.NewReader(`{"is_kids":false}`))
		req = req.WithContext(context.WithValue(req.Context(), claimsKey, kidsClaims))
		rec := httptest.NewRecorder()
		api.UpdateProfile(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for Kids UpdateProfile, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("DeleteProfile rejected for Kids token", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/profiles/kids-prof-1", strings.NewReader(`{}`))
		req = req.WithContext(context.WithValue(req.Context(), claimsKey, kidsClaims))
		rec := httptest.NewRecorder()
		api.DeleteProfile(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for Kids DeleteProfile, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("RequireAdmin rejected for Kids token even if user is admin", func(t *testing.T) {
		called := false
		handler := api.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
		req = req.WithContext(context.WithValue(req.Context(), claimsKey, kidsClaims))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if called || rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 and handler not called for Kids RequireAdmin, got %d called=%v", rec.Code, called)
		}
	})
}

func TestCanProfileAccessMediaFailClosedOnUnknownType(t *testing.T) {
	perms := CatalogPermissions{Movies: true, Series: true, Adult: true}
	if ok, _ := canProfileAccessMedia(perms, false, false, "UnknownType", nil); ok {
		t.Fatal("expected unknown media type to be rejected (fail-closed)")
	}
}

func TestAccountLockoutProgressionAndURLValidation(t *testing.T) {
	if got := computeAccountLockoutDuration(4); got != 0 {
		t.Fatalf("expected no lockout at 4 attempts, got %v", got)
	}
	if got := computeAccountLockoutDuration(5); got != 15*time.Minute {
		t.Fatalf("expected 15m lockout at 5 attempts, got %v", got)
	}
	if got := computeAccountLockoutDuration(10); got != 30*time.Minute {
		t.Fatalf("expected 30m lockout at 10 attempts, got %v", got)
	}
	if got := computeAccountLockoutDuration(15); got != 60*time.Minute {
		t.Fatalf("expected 60m lockout at 15 attempts, got %v", got)
	}

	if !validateHTTPURL("https://image.tmdb.org/t/p/w500/x.jpg") || !validateHTTPURL("") {
		t.Fatal("expected valid https/empty URLs to pass")
	}
	for _, bad := range []string{"javascript:alert(1)", "data:text/html,<script>", "ftp://example.com/a.jpg", "file:///etc/passwd"} {
		if validateHTTPURL(bad) {
			t.Fatalf("expected unsafe URL scheme %q to be rejected", bad)
		}
	}
}

func TestVerifyProfilePinLockoutGuard(t *testing.T) {
	hash, err := auth.HashBcrypt("1234")
	if err != nil {
		t.Fatalf("hash error: %v", err)
	}
	api := &API{
		pinLockout: auth.NewLockoutGuard(3, 5*time.Minute, 15*time.Minute, 30*time.Minute),
	}

	for i := 0; i < 2; i++ {
		st, _, _ := api.verifyProfilePinWithLockout("u1", "p1", "0000", &hash)
		if st != http.StatusForbidden {
			t.Fatalf("attempt %d: expected 403, got %d", i+1, st)
		}
	}
	// 3rd wrong PIN triggers 429 lockout
	st, _, rem := api.verifyProfilePinWithLockout("u1", "p1", "0000", &hash)
	if st != http.StatusTooManyRequests || rem <= 0 {
		t.Fatalf("expected 429 lockout on 3rd wrong PIN, got status=%d rem=%v", st, rem)
	}
	// Even the correct PIN is blocked during active lockout
	st, _, _ = api.verifyProfilePinWithLockout("u1", "p1", "1234", &hash)
	if st != http.StatusTooManyRequests {
		t.Fatalf("expected 429 during active PIN lockout, got %d", st)
	}
}

func TestStreamTokenUsesIsolatedSecretNotRawJWT(t *testing.T) {
	cfg := config.Config{
		JWTSecret:           strings.Repeat("j", 40),
		StreamURLTTLMinutes: 30,
	}
	api := &API{cfg: cfg}

	sc := streamTokenContext{
		ItemID:              "item-1",
		UserID:              "user-1",
		SessionVersion:      2,
		ProfileID:           "prof-1",
		IsKids:              true,
		R2Key:               "movies/Test/Test.mkv",
		AllowForceTranscode: false,
	}
	directURL := api.buildDirectStreamURL(nil, sc)
	idx := strings.Index(directURL, "st=")
	if idx < 0 {
		t.Fatalf("expected st param in %q", directURL)
	}
	tok := directURL[idx+3:]

	// Must FAIL verification if someone signs or verifies using raw JWT_SECRET
	if _, err := transcode.VerifyStreamToken(cfg.JWTSecret, tok); err == nil {
		t.Fatal("stream token must NOT verify under raw JWT_SECRET")
	}
	// Must SUCCEED under EffectiveStreamSecret with user & profile binding intact
	payload, err := transcode.VerifyStreamToken(cfg.EffectiveStreamSecret(), tok)
	if err != nil {
		t.Fatalf("expected verification under isolated stream secret: %v", err)
	}
	if payload.UserID != "user-1" || payload.SessionVersion != 2 || payload.ProfileID != "prof-1" || !payload.IsKids {
		t.Fatalf("unexpected bound stream token payload: %+v", payload)
	}
}

func TestKidsProfileBlockedByDefaultInCreateAndUpdate(t *testing.T) {
	api := &API{}
	stdClaims := &auth.Claims{
		UserID:         "user-1",
		Username:       "standard",
		IsAdmin:        false,
		SessionVersion: 1,
	}
	noKidsAccess := userAccess{
		ID:               "user-1",
		Username:         "standard",
		MaxProfiles:      3,
		AllowKidsProfile: false,
	}

	t.Run("CreateProfile rejects is_kids=true when allow_kids_profile=false", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/profiles", strings.NewReader(`{"name":"Niños","is_kids":true}`))
		ctx := context.WithValue(req.Context(), claimsKey, stdClaims)
		ctx = context.WithValue(ctx, userAccessKey, noKidsAccess)
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		api.CreateProfile(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for disallowed kids profile creation, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "kids_profile_disabled") {
			t.Fatalf("expected kids_profile_disabled code, got %s", rec.Body.String())
		}
	})

	t.Run("UpdateProfile rejects is_kids=true when allow_kids_profile=false", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/profiles/prof-1", strings.NewReader(`{"is_kids":true}`))
		ctx := context.WithValue(req.Context(), claimsKey, stdClaims)
		ctx = context.WithValue(ctx, userAccessKey, noKidsAccess)
		req = req.WithContext(ctx)
		rec := httptest.NewRecorder()
		api.UpdateProfile(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for disallowed kids profile update, got %d (%s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "kids_profile_disabled") {
			t.Fatalf("expected kids_profile_disabled code, got %s", rec.Body.String())
		}
	})
}
