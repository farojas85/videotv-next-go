package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const (
	TokenIssuer   = "videotv-api"
	TokenAudience = "videotv-client"
)

// Precomputed valid cost-12 bcrypt hash used to equalize login response timing
// when a requested username does not exist.
var dummyBcryptHash = mustDummyHash()

func mustDummyHash() string {
	b, err := bcrypt.GenerateFromPassword([]byte("videotv-dummy-timing-equalizer-password"), 12)
	if err != nil {
		return "$2a$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW"
	}
	return string(b)
}

type Claims struct {
	UserID         string `json:"uid"`
	Username       string `json:"username"`
	IsAdmin        bool   `json:"is_admin"`
	SessionVersion int    `json:"sv"`
	ProfileID      string `json:"pid,omitempty"`
	IsKids         bool   `json:"kids,omitempty"`
	jwt.RegisteredClaims
}

type TokenOptions struct {
	UserID         string
	Username       string
	IsAdmin        bool
	SessionVersion int
	ProfileID      string
	IsKids         bool
}

func randomJTI() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func SignToken(secret, userID, username string, isAdmin bool, ttl time.Duration) (string, error) {
	return SignTokenWithOptions(secret, TokenOptions{
		UserID:         userID,
		Username:       username,
		IsAdmin:        isAdmin,
		SessionVersion: 1,
	}, ttl)
}

func SignTokenWithOptions(secret string, opts TokenOptions, ttl time.Duration) (string, error) {
	now := time.Now()
	sv := opts.SessionVersion
	if sv <= 0 {
		sv = 1
	}
	claims := Claims{
		UserID:         opts.UserID,
		Username:       opts.Username,
		IsAdmin:        opts.IsAdmin,
		SessionVersion: sv,
		ProfileID:      strings.TrimSpace(opts.ProfileID),
		IsKids:         opts.IsKids,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        randomJTI(),
			Issuer:    TokenIssuer,
			Audience:  jwt.ClaimStrings{TokenAudience},
			Subject:   opts.UserID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func ParseToken(secret, tokenStr string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid token")
	}
	if claims.Issuer != "" && claims.Issuer != TokenIssuer {
		return nil, errors.New("invalid token issuer")
	}
	if len(claims.Audience) > 0 {
		matched := false
		for _, aud := range claims.Audience {
			if aud == TokenAudience {
				matched = true
				break
			}
		}
		if !matched {
			return nil, errors.New("invalid token audience")
		}
	}
	return claims, nil
}

// VerifyBcrypt verifies both standard $2a$/$2b$ and Laravel $2y$ bcrypt hashes.
func VerifyBcrypt(plain, hash string) bool {
	if hash == "" {
		return false
	}
	normalized := strings.Replace(hash, "$2y$", "$2a$", 1)
	return bcrypt.CompareHashAndPassword([]byte(normalized), []byte(plain)) == nil
}

// DummyBcryptVerify executes a cost-12 bcrypt comparison to mitigate username enumeration timing attacks.
func DummyBcryptVerify(plain string) {
	_ = bcrypt.CompareHashAndPassword([]byte(dummyBcryptHash), []byte(plain))
}

func HashBcrypt(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), 12)
	return string(b), err
}

func ExtractBearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	return ""
}
