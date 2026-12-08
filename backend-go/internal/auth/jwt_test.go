package auth

import (
	"testing"
	"time"
)

func TestJWTRoundTripAndBcrypt(t *testing.T) {
	tok, err := SignToken("test-secret", "user-1", "admin", true, time.Hour)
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
