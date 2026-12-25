package auth

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The values of RFC 6238, appendix B, cut to six digits.
func TestAppCodesFollowTheStandard(t *testing.T) {
	secret := []byte("12345678901234567890")
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got := AppCode(secret, AppStep(time.Unix(at, 0))); got != want {
			t.Errorf("at %d: %s, want %s", at, got, want)
		}
	}
}

func TestCheckAppCode(t *testing.T) {
	secret := NewAppSecret()
	now := time.Unix(1_800_000_015, 0)
	for steps, want := range map[int]bool{-3: false, -2: false, -1: true, 0: true, 1: true, 2: false} {
		at := now.Add(time.Duration(steps) * appPeriod)
		if step, ok := CheckAppCode(secret, AppCode(secret, AppStep(at)), now); ok != want || (ok && step != AppStep(at)) {
			t.Errorf("%d steps away: %v at %d", steps, ok, step)
		}
	}
	code := AppCode(secret, AppStep(now))
	if _, ok := CheckAppCode(secret, " "+code[:3]+" "+code[3:]+" ", now); !ok {
		t.Error("spaces are not accepted, but many apps show them")
	}
	for _, bad := range []string{"", code[:5], code + "0", "000000000000", "abcdef", "１２３４５６"} {
		if _, ok := CheckAppCode(secret, bad, now); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
	u, err := url.Parse(AppURL(secret, "Daily Rill", "ann & co@reader.example"))
	if err != nil || u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Daily Rill:ann & co@reader.example" || u.Query().Get("secret") != AppSecretText(secret) || u.Query().Get("issuer") != "Daily Rill" {
		t.Errorf("%v %v", u, err)
	}
	if strings.Contains(u.String(), "+") {
		t.Errorf("a plus sign in %s", u)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, hashes := NewRecoveryCodes()
	seen := map[string]bool{}
	for i, c := range codes {
		if len(c) != 19 || seen[c] || strings.Contains(hashes[i], c) {
			t.Errorf("code %q, stored as %q", c, hashes[i])
		}
		seen[c] = true
		for _, typed := range []string{strings.ToUpper(c), strings.ReplaceAll(c, "-", ""), " " + strings.ReplaceAll(c, "-", " - ") + "\n", strings.ReplaceAll(c, "0", "O"), strings.ReplaceAll(c, "1", "l")} {
			if HashRecoveryCode(typed) != hashes[i] {
				t.Errorf("%q is not recognised as %q", typed, c)
			}
		}
	}
	if len(codes) != recoveryCodes || HashRecoveryCode("") == hashes[0] {
		t.Error("unexpected codes")
	}
}

func TestSecretKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	key, err := LoadSecretKey(path)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("the secret of an app")
	locked := key.Lock(secret, "user 1")
	if locked == key.Lock(secret, "user 1") || strings.Contains(locked, "secret") {
		t.Error("not random or not locked:", locked)
	}
	again, err := LoadSecretKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Unlock(locked, "user 1"); err != nil || !bytes.Equal(got, secret) {
		t.Errorf("%q %v", got, err)
	}
	other, err := NewSecretKey(strings.Repeat("another key ", 4))
	if err != nil {
		t.Fatal(err)
	}
	flipped := locked[:len(locked)-3] + "AAA"
	for name, open := range map[string]func() ([]byte, error){
		"another key":  func() ([]byte, error) { return other.Unlock(locked, "user 1") },
		"another user": func() ([]byte, error) { return key.Unlock(locked, "user 2") },
		"changed":      func() ([]byte, error) { return key.Unlock(flipped, "user 1") },
		"empty":        func() ([]byte, error) { return key.Unlock("", "user 1") },
		"no version":   func() ([]byte, error) { return key.Unlock(strings.TrimPrefix(locked, lockVersion), "user 1") },
	} {
		if got, err := open(); !errors.Is(err, ErrWrongKey) || got != nil {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	if _, err := key.UnlockApp(key.LockApp(secret, 1), 2); !errors.Is(err, ErrWrongKey) {
		t.Error("the secret of one user can be given to another:", err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others can read the key: %v %v", info.Mode(), err)
	}
	if _, err := NewSecretKey("too short"); err == nil {
		t.Error("a short key was accepted")
	}
	if os.WriteFile(path, []byte("\n"), 0o600) != nil {
		t.Fatal()
	}
	if _, err := LoadSecretKey(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Error("an empty file:", err)
	}
}
