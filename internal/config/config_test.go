package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Load reads the environment, so these tests cannot run in parallel.
func clearEnv(t *testing.T) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "DAILYRILL_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
}

func TestLoad(t *testing.T) {
	clearEnv(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("from a file \r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oidc := map[string]string{"OIDC_ISSUER": "https://id.example", "OIDC_CLIENT_ID": "dr", "BASE_URL": "https://rss.example/"}
	with := func(base map[string]string, kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	for _, c := range []struct {
		name string
		env  map[string]string
		err  string // the variable named in the error
		ok   func(*Config) bool
	}{
		{name: "defaults", ok: func(c *Config) bool {
			return c.Listen == ":8080" && c.DataDir == "data" && c.Workers == 8 && c.PasswordLogin && c.BaseURL == nil && c.OIDC == nil && len(c.AllowPrivate) == 0 &&
				c.BackupEvery == 24*time.Hour && c.BackupKeep == 7
		}},
		{name: "values", env: map[string]string{"LISTEN": " :9 ", "WORKERS": "64", "BASE_URL": "http://a.example:81/", "TRUSTED_PROXIES": "10.1.2.3/8, 192.0.2.1 ::1"},
			ok: func(c *Config) bool {
				return c.Listen == ":9" && c.Workers == 64 && c.BaseURL.String() == "http://a.example:81" &&
					slices.Equal(c.TrustedProxies, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.0.2.1/32"), netip.MustParsePrefix("::1/128")})
			}},
		{name: "oidc", env: with(oidc, "OIDC_CLIENT_SECRET_FILE", secret, "OIDC_ALLOW_SIGNUP", "true", "OIDC_ALLOWED_GROUPS", "a,b", "PASSWORD_LOGIN", "false"),
			ok: func(c *Config) bool {
				return c.OIDC.ClientSecret == "from a file " && c.OIDC.AllowSignup && !c.PasswordLogin &&
					slices.Equal(c.OIDC.AllowedGroups, []string{"a", "b"}) && c.OIDC.RedirectURL == "https://rss.example/api/v1/auth/oidc/callback"
			}},
		{name: "admin from file", env: map[string]string{"ADMIN_USERNAME": "root", "ADMIN_PASSWORD_FILE": secret},
			ok: func(c *Config) bool { return c.AdminPassword == "from a file " }},
		{name: "secret key", env: map[string]string{"SECRET_KEY": " 32 characters are just long enough"}, ok: func(c *Config) bool { return c.SecretKey == "32 characters are just long enough" }},
		{name: "secret key too short", env: map[string]string{"SECRET_KEY": "31 characters are not enough...  "}, err: "SECRET_KEY"},
		{name: "database", env: map[string]string{"DATABASE_URL": "postgresql://u:p@h/d"}, ok: func(c *Config) bool { return c.DatabaseURL == "postgresql://u:p@h/d" }},
		{name: "backups", env: map[string]string{"BACKUP_EVERY": "7d", "BACKUP_KEEP": "30"}, ok: func(c *Config) bool { return c.BackupEvery == 7*24*time.Hour && c.BackupKeep == 30 }},
		{name: "hourly backups", env: map[string]string{"BACKUP_EVERY": "1h"}, ok: func(c *Config) bool { return c.BackupEvery == time.Hour }},
		{name: "no backups", env: map[string]string{"BACKUP_EVERY": "Off"}, ok: func(c *Config) bool { return c.BackupEvery == 0 }},
		{name: "backups without unit", env: map[string]string{"BACKUP_EVERY": "24"}, err: "BACKUP_EVERY"},
		{name: "backups never", env: map[string]string{"BACKUP_EVERY": "0h"}, err: "BACKUP_EVERY"},
		{name: "backups too often", env: map[string]string{"BACKUP_EVERY": "30m"}, err: "BACKUP_EVERY"},
		{name: "backups negative", env: map[string]string{"BACKUP_EVERY": "-1d"}, err: "BACKUP_EVERY"},
		{name: "backups too rarely", env: map[string]string{"BACKUP_EVERY": "367d"}, err: "BACKUP_EVERY"},
		{name: "backups overflow", env: map[string]string{"BACKUP_EVERY": "99999999999999d"}, err: "BACKUP_EVERY"},
		{name: "keep none", env: map[string]string{"BACKUP_KEEP": "0"}, err: "BACKUP_KEEP"},
		{name: "other database", env: map[string]string{"DATABASE_URL": "mysql://u:p@h/d"}, err: "DATABASE_URL"},
		{name: "workers low", env: map[string]string{"WORKERS": "0"}, err: "WORKERS"},
		{name: "workers high", env: map[string]string{"WORKERS": "65"}, err: "WORKERS"},
		{name: "workers text", env: map[string]string{"WORKERS": "many"}, err: "WORKERS"},
		{name: "bool", env: map[string]string{"PASSWORD_LOGIN": "maybe"}, err: "PASSWORD_LOGIN"},
		{name: "network", env: map[string]string{"ALLOW_PRIVATE_NETWORKS": "10.0.0.0/8,lan"}, err: "ALLOW_PRIVATE_NETWORKS"},
		{name: "base path", env: map[string]string{"BASE_URL": "https://a.example/rss"}, err: "BASE_URL"},
		{name: "base scheme", env: map[string]string{"BASE_URL": "ftp://a.example"}, err: "BASE_URL"},
		{name: "base host", env: map[string]string{"BASE_URL": "a.example"}, err: "BASE_URL"},
		{name: "admin half", env: map[string]string{"ADMIN_USERNAME": "root"}, err: "ADMIN_USERNAME"},
		{name: "missing secret file", env: map[string]string{"ADMIN_USERNAME": "r", "ADMIN_PASSWORD_FILE": secret + "x"}, err: "ADMIN_PASSWORD_FILE"},
		{name: "oidc without client", env: with(oidc, "OIDC_CLIENT_ID", ""), err: "OIDC_CLIENT_ID"},
		{name: "oidc without base", env: with(oidc, "BASE_URL", ""), err: "BASE_URL"},
		{name: "no way to log in", env: map[string]string{"PASSWORD_LOGIN": "false"}, err: "PASSWORD_LOGIN"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv("DAILYRILL_"+k, v)
			}
			cfg, err := Load()
			switch {
			case c.err != "":
				if err == nil || !strings.HasPrefix(err.Error(), "DAILYRILL_"+c.err+" ") {
					t.Fatalf("error %v, want one about %s", err, c.err)
				}
			case err != nil:
				t.Fatal(err)
			case !c.ok(cfg):
				t.Fatalf("config %+v %+v", cfg, cfg.OIDC)
			}
		})
	}
}
