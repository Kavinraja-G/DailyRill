// Package config reads settings from DAILYRILL_* environment variables.
// docs/configuration.md describes them for users.
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Kavinraja-G/DailyRill/internal/auth"
)

type Config struct {
	Listen         string
	DataDir        string
	DatabaseURL    string   // Postgres; empty means SQLite in DataDir
	BaseURL        *url.URL // nil when not set
	Workers        int
	AllowPrivate   []netip.Prefix
	TrustedProxies []netip.Prefix
	PasswordLogin  bool
	AdminUsername  string
	AdminPassword  string
	OIDC           *auth.OIDCConfig // nil when not set
	OIDCName       string
	SecretKey      string        // empty means a file in DataDir
	BackupEvery    time.Duration // whole hours; 0 means never
	BackupKeep     int
}

func Load() (*Config, error) {
	e := &env{}
	c := &Config{
		Listen:         e.str("LISTEN", ":8080"),
		DataDir:        e.str("DATA_DIR", "data"),
		DatabaseURL:    strings.TrimSpace(e.secret("DATABASE_URL")),
		Workers:        e.num("WORKERS", 8, 1, 64),
		AllowPrivate:   e.prefixes("ALLOW_PRIVATE_NETWORKS"),
		TrustedProxies: e.prefixes("TRUSTED_PROXIES"),
		PasswordLogin:  e.boolean("PASSWORD_LOGIN", true),
		AdminUsername:  e.str("ADMIN_USERNAME", ""),
		AdminPassword:  e.secret("ADMIN_PASSWORD"),
		OIDCName:       e.str("OIDC_NAME", "single sign-on"),
		SecretKey:      strings.TrimSpace(e.secret("SECRET_KEY")),
		BackupEvery:    e.interval("BACKUP_EVERY", "24h"),
		BackupKeep:     e.num("BACKUP_KEEP", 7, 1, 1000),
	}
	if raw := e.str("BASE_URL", ""); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
			e.fail("BASE_URL", "must look like https://reader.example.com, without a path")
		} else {
			c.BaseURL = &url.URL{Scheme: u.Scheme, Host: u.Host}
		}
	}
	if c.DatabaseURL != "" && !strings.HasPrefix(c.DatabaseURL, "postgres://") && !strings.HasPrefix(c.DatabaseURL, "postgresql://") {
		e.fail("DATABASE_URL", "must look like postgres://user:password@host/database")
	}
	if c.SecretKey != "" && len(c.SecretKey) < 32 {
		e.fail("SECRET_KEY", "must have at least 32 characters, such as from: openssl rand -hex 32")
	}
	if (c.AdminUsername == "") != (c.AdminPassword == "") {
		e.fail("ADMIN_USERNAME", "and DAILYRILL_ADMIN_PASSWORD must be set together")
	}
	if issuer := e.str("OIDC_ISSUER", ""); issuer != "" {
		c.OIDC = &auth.OIDCConfig{
			Issuer:         issuer,
			ClientID:       e.str("OIDC_CLIENT_ID", ""),
			ClientSecret:   e.secret("OIDC_CLIENT_SECRET"),
			Scopes:         e.list("OIDC_SCOPES"),
			GroupsClaim:    e.str("OIDC_GROUPS_CLAIM", ""),
			AllowSignup:    e.boolean("OIDC_ALLOW_SIGNUP", false),
			AllowedGroups:  e.list("OIDC_ALLOWED_GROUPS"),
			AllowedDomains: e.list("OIDC_ALLOWED_DOMAINS"),
		}
		if c.OIDC.ClientID == "" {
			e.fail("OIDC_CLIENT_ID", "is required when DAILYRILL_OIDC_ISSUER is set")
		}
		if c.BaseURL == nil {
			e.fail("BASE_URL", "is required when DAILYRILL_OIDC_ISSUER is set")
		} else {
			c.OIDC.RedirectURL = c.BaseURL.String() + "/api/v1/auth/oidc/callback"
		}
	}
	if !c.PasswordLogin && c.OIDC == nil {
		e.fail("PASSWORD_LOGIN", "cannot be off unless OIDC is set up")
	}
	return c, e.err
}

type env struct{ err error }

func (e *env) fail(name, msg string) {
	if e.err == nil {
		e.err = fmt.Errorf("DAILYRILL_%s %s", name, msg)
	}
}

func (e *env) str(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv("DAILYRILL_" + name)); v != "" {
		return v
	}
	return fallback
}

// secret also accepts NAME_FILE, the usual way to pass Docker secrets.
func (e *env) secret(name string) string {
	if path := e.str(name+"_FILE", ""); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			e.fail(name+"_FILE", "could not be read: "+err.Error())
		}
		return strings.TrimRight(string(b), "\r\n")
	}
	return os.Getenv("DAILYRILL_" + name)
}

func (e *env) boolean(name string, fallback bool) bool {
	v, err := strconv.ParseBool(e.str(name, strconv.FormatBool(fallback)))
	if err != nil {
		e.fail(name, "must be true or false")
	}
	return v
}

func (e *env) num(name string, fallback, lo, hi int) int {
	v, err := strconv.Atoi(e.str(name, strconv.Itoa(fallback)))
	if err != nil || v < lo || v > hi {
		e.fail(name, fmt.Sprintf("must be a number from %d to %d", lo, hi))
	}
	return v
}

// interval reads whole hours or days, such as 12h or 7d. "off" gives 0.
func (e *env) interval(name, fallback string) time.Duration {
	v := e.str(name, fallback)
	if strings.EqualFold(v, "off") {
		return 0
	}
	unit := time.Hour
	number, ok := strings.CutSuffix(v, "h")
	if !ok {
		unit = 24 * time.Hour
		number, ok = strings.CutSuffix(v, "d")
	}
	n, err := strconv.Atoi(number)
	d := time.Duration(n) * unit
	if !ok || err != nil || n < 1 || n > 9999 || d > 366*24*time.Hour {
		e.fail(name, "must be a time from 1h to 366d, such as 12h or 7d, or off")
		return 0
	}
	return d
}

func (e *env) list(name string) []string {
	return strings.FieldsFunc(e.str(name, ""), func(r rune) bool { return r == ',' || r == ' ' })
}

func (e *env) prefixes(name string) (out []netip.Prefix) {
	for _, s := range e.list(name) {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			addr, addrErr := netip.ParseAddr(s)
			if addrErr != nil {
				e.fail(name, "must list networks such as 192.168.1.0/24")
				continue
			}
			p = netip.PrefixFrom(addr, addr.BitLen())
		}
		out = append(out, p.Masked())
	}
	return out
}
