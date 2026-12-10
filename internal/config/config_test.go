package config_test

import (
	"testing"

	"github.com/jsmccrumb/wishlist/internal/config"
)

// @spec UI-001, UI-003
func TestBasePathAndCookieSecure(t *testing.T) {
	cases := []struct {
		in     string
		norm   string
		prefix string
	}{
		{"", "/", ""},
		{"/", "/", ""},
		{"wishlist", "/wishlist", "/wishlist"},
		{"/wishlist/", "/wishlist", "/wishlist"},
		{"/a/b/", "/a/b", "/a/b"},
	}
	for _, tc := range cases {
		norm := config.NormalizeBasePath(tc.in)
		if norm != tc.norm {
			t.Fatalf("NormalizeBasePath(%q) = %q, want %q", tc.in, norm, tc.norm)
		}
		cfg := config.Config{BasePath: norm}
		if got := cfg.PathPrefix(); got != tc.prefix {
			t.Fatalf("PathPrefix(%q) = %q, want %q", tc.in, got, tc.prefix)
		}
	}

	// @spec UI-003: explicit COOKIE_SECURE overrides HTTPS/BaseURL
	f := false
	tr := true
	cfgFalse := config.Config{BaseURL: "https://example.com", CookieSecure: &f}
	if cfgFalse.ShouldSetSecureCookie(true, "https") {
		t.Fatalf("expected explicit COOKIE_SECURE=false to override HTTPS")
	}
	cfgTrue := config.Config{BaseURL: "http://localhost:8080", CookieSecure: &tr}
	if !cfgTrue.ShouldSetSecureCookie(false, "") {
		t.Fatalf("expected explicit COOKIE_SECURE=true to force Secure")
	}
	cfgAutoHTTPS := config.Config{BaseURL: "https://example.com"}
	if !cfgAutoHTTPS.ShouldSetSecureCookie(false, "") {
		t.Fatalf("expected https BASE_URL to default Secure=true")
	}
	cfgAutoHTTP := config.Config{BaseURL: "http://127.0.0.1:8043"}
	if cfgAutoHTTP.ShouldSetSecureCookie(false, "") {
		t.Fatalf("expected plain HTTP to default Secure=false")
	}
	if !cfgAutoHTTP.ShouldSetSecureCookie(true, "") {
		t.Fatalf("expected TLS request to default Secure=true")
	}
	if !cfgAutoHTTP.ShouldSetSecureCookie(false, "https") {
		t.Fatalf("expected X-Forwarded-Proto=https to default Secure=true")
	}
}

// @spec STORE-001, STORE-002
func TestStoreConfigValidation(t *testing.T) {
	// Partial Neo4j config without -no-env must fail fast
	cfgPartial := config.Config{Neo4jURI: "bolt://localhost:7687"}
	if err := cfgPartial.ValidateStoreConfig(); err == nil {
		t.Fatalf("expected error for partial Neo4j config")
	}

	// Partial Neo4j config WITH -no-env is allowed (uses GraphStore)
	cfgNoEnv := config.Config{Neo4jURI: "bolt://localhost:7687", NoEnv: true}
	if err := cfgNoEnv.ValidateStoreConfig(); err != nil {
		t.Fatalf("expected -no-env to allow GraphStore fallback, got %v", err)
	}

	// All unset -> valid (GraphStore fallback)
	cfgEmpty := config.Config{}
	if err := cfgEmpty.ValidateStoreConfig(); err != nil {
		t.Fatalf("expected empty Neo4j config to be valid, got %v", err)
	}
	if cfgEmpty.UseNeo4j() {
		t.Fatalf("expected UseNeo4j() == false when Neo4j vars unset")
	}

	// All 3 set with MockStore -> UseNeo4j() == false (forces in-memory GraphStore)
	cfgMock := config.Config{Neo4jURI: "bolt://localhost:7687", Neo4jUser: "neo4j", Neo4jPass: "pass", MockStore: true}
	if err := cfgMock.ValidateStoreConfig(); err != nil {
		t.Fatalf("expected MockStore config to be valid, got %v", err)
	}
	if cfgMock.UseNeo4j() {
		t.Fatalf("expected UseNeo4j() == false when MockStore is true")
	}

	// All 3 set without -no-env or MockStore -> UseNeo4j() == true
	cfgFull := config.Config{Neo4jURI: "bolt://localhost:7687", Neo4jUser: "neo4j", Neo4jPass: "pass"}
	if err := cfgFull.ValidateStoreConfig(); err != nil {
		t.Fatalf("expected full Neo4j config to be valid, got %v", err)
	}
	if !cfgFull.UseNeo4j() {
		t.Fatalf("expected UseNeo4j() == true when all 3 vars set")
	}
}
