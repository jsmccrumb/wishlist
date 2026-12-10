package config

import (
	"bufio"
	"errors"
	"flag"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	ListenAddr   string
	BasePath     string
	BaseURL      string
	Neo4jURI     string
	Neo4jUser    string
	Neo4jPass    string
	CookieSecure *bool
	SMTPHost     string
	SMTPPort     string
	SMTPUser     string
	SMTPPass     string
	SMTPFrom     string
	NoEnv        bool
	MockStore    bool
}

// @spec UI-001
func NormalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return p
}

// @spec UI-001
func (c Config) PathPrefix() string {
	norm := NormalizeBasePath(c.BasePath)
	if norm == "/" {
		return ""
	}
	return norm
}

// @spec UI-003
func (c Config) ShouldSetSecureCookie(isTLS bool, forwardedProto string) bool {
	if c.CookieSecure != nil {
		return *c.CookieSecure
	}
	if isTLS || strings.EqualFold(strings.TrimSpace(forwardedProto), "https") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.BaseURL)), "https://") {
		return true
	}
	return false
}

// @spec STORE-001, STORE-002
func (c Config) UseNeo4j() bool {
	return !c.NoEnv && !c.MockStore && c.Neo4jURI != "" && c.Neo4jUser != "" && c.Neo4jPass != ""
}

// @spec STORE-001, STORE-002
func (c Config) ValidateStoreConfig() error {
	if c.NoEnv || c.MockStore {
		return nil
	}
	setCount := 0
	for _, v := range []string{c.Neo4jURI, c.Neo4jUser, c.Neo4jPass} {
		if strings.TrimSpace(v) != "" {
			setCount++
		}
	}
	if setCount > 0 && setCount < 3 {
		return errors.New("partial Neo4j configuration: NEO4J_URI, NEO4J_USER, and NEO4J_PASSWORD must all be set or all unset")
	}
	return nil
}

// @spec UI-001, STORE-001
func Load(args []string) (Config, error) {
	fs := flag.NewFlagSet("wishlist", flag.ContinueOnError)
	noEnv := fs.Bool("no-env", false, "skip reading .env and use ephemeral in-memory GraphStore + DevOutbox")
	mockStore := fs.Bool("mock-store", false, "force ephemeral in-memory GraphStore even when Neo4j env vars are set")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if !*noEnv {
		loadDotEnv(".env")
	}

	envMock := false
	if raw := strings.TrimSpace(os.Getenv("WISHLIST_MOCK_STORE")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, errors.New("invalid WISHLIST_MOCK_STORE boolean")
		}
		envMock = b
	}

	cfg := Config{
		ListenAddr: envOrDefault("LISTEN_ADDR", ":8080"),
		BasePath:   NormalizeBasePath(os.Getenv("BASE_PATH")),
		BaseURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("BASE_URL")), "/"),
		Neo4jURI:   strings.TrimSpace(os.Getenv("NEO4J_URI")),
		Neo4jUser:  strings.TrimSpace(os.Getenv("NEO4J_USER")),
		Neo4jPass:  strings.TrimSpace(os.Getenv("NEO4J_PASSWORD")),
		SMTPHost:   strings.TrimSpace(os.Getenv("SMTP_HOST")),
		SMTPPort:   envOrDefault("SMTP_PORT", "587"),
		SMTPUser:   strings.TrimSpace(os.Getenv("SMTP_USER")),
		SMTPPass:   strings.TrimSpace(os.Getenv("SMTP_PASS")),
		SMTPFrom:   envOrDefault("SMTP_FROM", "noreply@wishlist.local"),
		NoEnv:      *noEnv,
		MockStore:  *mockStore || envMock,
	}
	if raw := strings.TrimSpace(os.Getenv("COOKIE_SECURE")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, errors.New("invalid COOKIE_SECURE boolean")
		}
		cfg.CookieSecure = &b
	}
	if err := cfg.ValidateStoreConfig(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func envOrDefault(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}
