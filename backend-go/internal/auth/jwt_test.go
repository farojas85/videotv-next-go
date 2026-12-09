package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestJWTRoundTripAndBcrypt(t *testing.T) {
	tok, err := SignTokenWithOptions("test-secret", TokenOptions{
		UserID:         "user-1",
		Username:       "admin",
		IsAdmin:        true,
		SessionVersion: 3,
		ProfileID:      "prof-kids-1",
		IsKids:         true,
	}, time.Hour)
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	claims, err := ParseToken("test-secret", tok)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if claims.UserID != "user-1" || claims.Username != "admin" || !claims.IsAdmin {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if claims.SessionVersion != 3 || claims.ProfileID != "prof-kids-1" || !claims.IsKids {
		t.Fatalf("unexpected session/profile claims: %+v", claims)
	}
	if claims.ID == "" || claims.Issuer != TokenIssuer {
		t.Fatalf("expected jti and issuer, got id=%q iss=%q", claims.ID, claims.Issuer)
	}

	hash, err := HashBcrypt("1234")
	if err != nil {
		t.Fatalf("hash failed: %v", err)
	}
	if !VerifyBcrypt("1234", hash) {
		t.Fatal("expected valid bcrypt verification")
	}
	if VerifyBcrypt("9999", hash) {
		t.Fatal("expected invalid bcrypt verification")
	}
}

func TestKeyLimiterEvictsIdleAndCapsMemory(t *testing.T) {
	now := time.Now()
	kl := NewKeyLimiterWithBounds(rate.Every(time.Second), 2, 5*time.Minute, 3)
	kl.cleanupEvery = 0
	kl.nowFunc = func() time.Time { return now }

	kl.Allow("ip-1")
	kl.Allow("ip-2")
	kl.Allow("ip-3")
	if kl.Len() != 3 {
		t.Fatalf("expected 3 entries, got %d", kl.Len())
	}

	// Adding a 4th key must respect maxEntries=3
	now = now.Add(time.Second)
	kl.Allow("ip-4")
	if kl.Len() != 3 {
		t.Fatalf("expected cap at 3 entries, got %d", kl.Len())
	}

	// Advance past idleTTL and ensure old entries are purged
	now = now.Add(10 * time.Minute)
	kl.Allow("ip-fresh")
	if kl.Len() != 1 {
		t.Fatalf("expected old entries evicted leaving 1, got %d", kl.Len())
	}
}

func TestLockoutGuardProgressiveLockout(t *testing.T) {
	now := time.Now()
	guard := NewLockoutGuard(3, 5*time.Minute, 20*time.Minute, 30*time.Minute)
	guard.nowFunc = func() time.Time { return now }

	for i := 1; i <= 2; i++ {
		locked, _, attempts := guard.RecordFailure("alice")
		if locked || attempts != i {
			t.Fatalf("attempt %d: expected unlocked, got locked=%v attempts=%d", i, locked, attempts)
		}
	}

	locked, retryAfter, _ := guard.RecordFailure("alice")
	if !locked || retryAfter != 5*time.Minute {
		t.Fatalf("expected 5m lockout on 3rd failure, got locked=%v retry=%v", locked, retryAfter)
	}

	if isLocked, rem := guard.Check("alice"); !isLocked || rem != 5*time.Minute {
		t.Fatalf("expected active lockout, got locked=%v rem=%v", isLocked, rem)
	}

	// Expire first lockout, trigger second -> escalates to 10m
	now = now.Add(6 * time.Minute)
	if isLocked, _ := guard.Check("alice"); isLocked {
		t.Fatal("expected lockout to expire")
	}
	guard.RecordFailure("alice")
	guard.RecordFailure("alice")
	locked, retryAfter, _ = guard.RecordFailure("alice")
	if !locked || retryAfter != 10*time.Minute {
		t.Fatalf("expected escalated 10m lockout, got locked=%v retry=%v", locked, retryAfter)
	}

	// Reset clears lockout
	guard.Reset("alice")
	if isLocked, _ := guard.Check("alice"); isLocked {
		t.Fatal("expected reset to clear lockout")
	}
}

func TestTrustedProxyResolverIgnoresSpoofedHeaders(t *testing.T) {
	resolver := NewTrustedProxyResolver([]string{"127.0.0.1/32", "172.16.0.0/12"})

	// 1. Direct untrusted client spoofing True-Client-IP, X-Real-IP, X-Forwarded-For
	req := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)
	req.RemoteAddr = "198.51.100.77:54321"
	req.Header.Set("True-Client-IP", "1.2.3.4")
	req.Header.Set("X-Real-IP", "5.6.7.8")
	req.Header.Set("X-Forwarded-For", "9.10.11.12")
	if got := resolver.ClientIP(req); got != "198.51.100.77" {
		t.Fatalf("untrusted peer spoofed IP: got %q, want 198.51.100.77", got)
	}

	// 2. Request from trusted nginx proxy: ignores True-Client-IP and reads rightmost untrusted XFF hop
	req2 := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)
	req2.RemoteAddr = "172.18.0.5:41234"
	req2.Header.Set("True-Client-IP", "6.6.6.6")
	req2.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.42, 127.0.0.1")
	if got := resolver.ClientIP(req2); got != "203.0.113.42" {
		t.Fatalf("expected rightmost untrusted XFF hop 203.0.113.42, got %q", got)
	}

	// 3. Trusted proxy with X-Real-IP only
	req3 := httptest.NewRequest(http.MethodGet, "/api/auth/login", nil)
	req3.RemoteAddr = "127.0.0.1:8090"
	req3.Header.Set("True-Client-IP", "8.8.8.8")
	req3.Header.Set("X-Real-IP", "203.0.113.99")
	if got := resolver.ClientIP(req3); got != "203.0.113.99" {
		t.Fatalf("expected X-Real-IP 203.0.113.99, got %q", got)
	}
}
