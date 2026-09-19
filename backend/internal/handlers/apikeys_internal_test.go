package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/afa/blueprint/backend/pkg/middleware"
)

// The raw key is minted once; the two halves the store needs (the lookup prefix
// and the fingerprint) must both be derivable from the raw value alone.
func TestNewAPIKeyDerivesPrefixAndFingerprint(t *testing.T) {
	raw, prefix, hash, err := newAPIKey()
	if err != nil {
		t.Fatalf("mint key: %v", err)
	}
	if !strings.HasPrefix(raw, apiKeyPrefixMarker+"_") {
		t.Fatalf("raw key %q does not carry the %q marker", raw, apiKeyPrefixMarker)
	}
	if len(prefix) != apiKeyPrefixBytes*2 {
		t.Fatalf("prefix %q: want %d hex chars", prefix, apiKeyPrefixBytes*2)
	}
	if got := apiKeyPrefix(raw); got != prefix {
		t.Fatalf("apiKeyPrefix(%q) = %q, want %q", raw, got, prefix)
	}
	sum := sha256.Sum256([]byte(raw))
	if want := hex.EncodeToString(sum[:]); hash != want {
		t.Fatalf("hash is not the SHA-256 of the raw key: %q vs %q", hash, want)
	}
	if matchesAPIKeyHash(strings.ToUpper(raw), hash) {
		t.Fatal("a different key matched the stored fingerprint")
	}
	if !matchesAPIKeyHash(raw, hash) {
		t.Fatal("the minted key does not match its own fingerprint")
	}
}

func TestNewAPIKeyIsUniquePerCall(t *testing.T) {
	seen := make(map[string]struct{}, 64)
	for range 64 {
		raw, _, _, err := newAPIKey()
		if err != nil {
			t.Fatalf("mint key: %v", err)
		}
		if _, ok := seen[raw]; ok {
			t.Fatalf("minted a duplicate key: %q", raw)
		}
		seen[raw] = struct{}{}
	}
}

// A credential that is not a well-formed key must not reach the database, so the
// prefix parser is the gate that rejects it.
func TestAPIKeyPrefixRejectsMalformedKeys(t *testing.T) {
	raw, prefix, _, err := newAPIKey()
	if err != nil {
		t.Fatalf("mint key: %v", err)
	}

	malformed := map[string]string{
		"empty":          "",
		"no marker":      strings.TrimPrefix(raw, apiKeyPrefixMarker+"_"),
		"short prefix":   "bp_" + prefix[2:] + "_" + strings.Repeat("a", 32),
		"short secret":   "bp_" + prefix + "_" + strings.Repeat("a", 31),
		"upper case":     strings.ToUpper(raw),
		"non hex":        "bp_" + strings.Repeat("z", len(prefix)) + "_" + strings.Repeat("a", 32),
		"extra segment":  raw + "_extra",
		"padding spaces": " " + raw,
		"session token":  "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0",
	}
	for name, key := range malformed {
		if got := apiKeyPrefix(key); got != "" {
			t.Fatalf("%s: apiKeyPrefix(%q) = %q, want empty", name, key, got)
		}
	}
}

func TestNormalizeScopes(t *testing.T) {
	t.Run("deduplicates and keeps order", func(t *testing.T) {
		scopes, err := NormalizeScopes([]string{"flags:read", " flags:read ", "banners:read"})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		if len(scopes) != 2 || scopes[0] != "flags:read" || scopes[1] != "banners:read" {
			t.Fatalf("got %v, want [flags:read banners:read]", scopes)
		}
	})

	t.Run("rejects an empty grant set", func(t *testing.T) {
		if _, err := NormalizeScopes(nil); err == nil {
			t.Fatal("an empty scope list was accepted")
		}
	})

	t.Run("rejects a scope without a resource", func(t *testing.T) {
		for _, scope := range []string{"flags", "flags:", ":read", "flags read", "Flags:Read"} {
			if _, err := NormalizeScopes([]string{scope}); err == nil {
				t.Fatalf("scope %q was accepted", scope)
			}
		}
	})

	t.Run("accepts the wildcard", func(t *testing.T) {
		scopes, err := NormalizeScopes([]string{middleware.ScopeWildcard})
		if err != nil {
			t.Fatalf("normalize: %v", err)
		}
		if len(scopes) != 1 || scopes[0] != middleware.ScopeWildcard {
			t.Fatalf("got %v, want the wildcard alone", scopes)
		}
	})
}
