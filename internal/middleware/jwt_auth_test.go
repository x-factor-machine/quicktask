package middleware

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer   = "http://quicktask-auth"
	testAudience = "quicktask"
)

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func claims(mods ...func(jwt.MapClaims)) jwt.MapClaims {
	c := jwt.MapClaims{
		"user_id": "demo-service",
		"iss":     testIssuer,
		"aud":     []string{testAudience},
		"iat":     time.Now().Unix(),
		"exp":     time.Now().Add(15 * time.Minute).Unix(),
	}
	for _, m := range mods {
		m(c)
	}
	return c
}

func sign(t *testing.T, method jwt.SigningMethod, key interface{}, c jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(method, c).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// do runs a request through the middleware and returns the status code and the
// user id seen by the downstream handler ("" if it was not reached).
func do(t *testing.T, pub *rsa.PublicKey, authHeader string) (int, string) {
	t.Helper()
	var seen string
	h := JWTAuth(JWTConfig{PublicKey: pub, Issuer: testIssuer, Audience: testAudience})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen, _ = r.Context().Value(UserIDKey).(string)
			w.WriteHeader(http.StatusOK)
		}))
	req := httptest.NewRequest(http.MethodPost, "/v1/users", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, seen
}

func TestJWTAuth_ValidToken(t *testing.T) {
	key := newKey(t)
	code, user := do(t, &key.PublicKey, "Bearer "+sign(t, jwt.SigningMethodRS256, key, claims()))
	if code != http.StatusOK || user != "demo-service" {
		t.Fatalf("got %d user=%q, want 200 demo-service", code, user)
	}
}

func TestJWTAuth_AudienceAsString(t *testing.T) {
	key := newKey(t)
	c := claims(func(c jwt.MapClaims) { c["aud"] = testAudience })
	if code, _ := do(t, &key.PublicKey, "Bearer "+sign(t, jwt.SigningMethodRS256, key, c)); code != http.StatusOK {
		t.Fatalf("got %d, want 200", code)
	}
}

func TestJWTAuth_Rejections(t *testing.T) {
	key := newKey(t)
	other := newKey(t)
	pub := &key.PublicKey

	hmacSecret := []byte(string(x509.MarshalPKCS1PublicKey(pub))) // classic alg-confusion attempt

	tests := []struct {
		name   string
		header string
	}{
		{"no header", ""},
		{"not bearer", "Basic abc"},
		{"garbage token", "Bearer not-a-jwt"},
		{"wrong signing key", "Bearer " + sign(t, jwt.SigningMethodRS256, other, claims())},
		{"expired", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			c["exp"] = time.Now().Add(-time.Hour).Unix()
		}))},
		{"missing exp", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			delete(c, "exp")
		}))},
		{"wrong issuer", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			c["iss"] = "http://evil"
		}))},
		{"wrong audience", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			c["aud"] = []string{"other"}
		}))},
		{"missing user_id", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			delete(c, "user_id")
		}))},
		{"empty user_id", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			c["user_id"] = ""
		}))},
		{"non-string user_id", "Bearer " + sign(t, jwt.SigningMethodRS256, key, claims(func(c jwt.MapClaims) {
			c["user_id"] = 42
		}))},
		{"alg HS256 signed with public key bytes", "Bearer " + sign(t, jwt.SigningMethodHS256, hmacSecret, claims())},
		{"alg none", "Bearer " + sign(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, claims())},
		{"alg RS512", "Bearer " + sign(t, jwt.SigningMethodRS512, key, claims())},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, user := do(t, pub, tc.header)
			if code != http.StatusUnauthorized {
				t.Fatalf("got %d, want 401", code)
			}
			if user != "" {
				t.Fatalf("handler must not be reached, saw user %q", user)
			}
		})
	}
}

func TestLoadRSAPublicKey(t *testing.T) {
	key := newKey(t)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good := filepath.Join(dir, "public.pem")
	if err := os.WriteFile(good, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadRSAPublicKey(good)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !loaded.Equal(&key.PublicKey) {
		t.Error("loaded key differs from original")
	}

	bad := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(bad, []byte("not pem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRSAPublicKey(bad); err == nil {
		t.Error("expected error for invalid PEM")
	}
	if _, err := LoadRSAPublicKey(filepath.Join(dir, "missing.pem")); err == nil {
		t.Error("expected error for missing file")
	}
}
