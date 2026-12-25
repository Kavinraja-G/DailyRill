package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestPassword(t *testing.T) {
	ctx := context.Background()
	hash, err := HashPassword(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected format %q", hash)
	}
	other, _ := HashPassword(ctx, "correct horse battery")
	if other == hash {
		t.Fatal("salt not random")
	}
	for _, c := range []struct {
		hash, password string
		want           bool
	}{
		{hash, "correct horse battery", true},
		{hash, "wrong password!", false},
		{"", "correct horse battery", false},
		{"", "", false},
	} {
		got, err := VerifyPassword(ctx, c.hash, c.password)
		if err != nil || got != c.want {
			t.Errorf("Verify(%q, %q) = %v, %v", c.hash, c.password, got, err)
		}
	}
}

func TestVerifyRejectsBadHashes(t *testing.T) {
	b64 := base64.RawStdEncoding
	salt, key := b64.EncodeToString(make([]byte, 16)), b64.EncodeToString(make([]byte, 32))
	build := func(params, s, k string) string { return "$argon2id$v=19$" + params + "$" + s + "$" + k }
	for _, hash := range []string{
		"nonsense",
		build("m=4294967295,t=2,p=1", salt, key),
		build("m=19456,t=1000000,p=1", salt, key),
		build("m=19456,t=0,p=1", salt, key),
		build("m=19456,t=2,p=0", salt, key),
		build("m=19456,t=2,p=1,x=1", salt, key),
		build("m=19456,t=2,p=1", "", key),
		build("m=19456,t=2,p=1", salt, ""),
	} {
		if ok, err := VerifyPassword(context.Background(), hash, "password123"); ok || err == nil {
			t.Errorf("%q: got %v, %v", hash, ok, err)
		}
	}
}

func TestHashingWaitsForSlot(t *testing.T) {
	hashSlots <- struct{}{}
	hashSlots <- struct{}{}
	defer func() { <-hashSlots; <-hashSlots }()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	var err error
	go func() {
		defer wg.Done()
		_, err = HashPassword(ctx, "password123")
	}()
	cancel()
	wg.Wait()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestValidatePassword(t *testing.T) {
	for n, want := range map[int]bool{0: false, 11: false, 12: true, 256: true, 257: false} {
		if got := ValidatePassword(string([]rune(strings.Repeat("éx", 200))[:n]), "ann") == nil; got != want {
			t.Errorf("length %d: valid = %v", n, got)
		}
	}
	for _, easy := range []string{
		"password1234", "Password123!", "P@ssw0rd2026!", "passwordpassword", "123456789012", "210987654321", "qwertyuiop12", "qwertzuiop[]", "asdfghjkl123",
		"aaaaaaaaaaaaaaaa", "abcdefghijklm", "111122223333", "1q2w3e4r1q2w3e4r", "iloveyou2026", "Welcome2026!!", "summer-2026-!", "DailyRill2026", "admin@admin.12",
		"marta1234567", "Marta.Lopez.2026", "m4rt4_m4rt4_m4rt4", "ILoveYou!!!!", "йцукенгшщзхъ", "Letmein.Letmein", "MyPassword2026",
	} {
		if ValidatePassword(easy, "marta.lopez") == nil {
			t.Errorf("%q was accepted with an effort of %d", easy, effort(easy, "marta.lopez"))
		}
	}
	for _, good := range []string{
		"correct horse battery staple", "a long password", "long enough password", "xK9#mQ2$vL7p", "h7rj2kq9w4mz", "gVqTnWcRbXzL", "839201746352", "мой любимый старый велосипед",
		"犬が庭で静かに眠っている朝", "Fluffy ate 3 green socks", "tide-lamp-orbit",
	} {
		if err := ValidatePassword(good, "marta.lopez"); err != nil {
			t.Errorf("%q: %v (effort %d)", good, err, effort(good, "marta.lopez"))
		}
	}
	// The name matters only to the person who has it, and very short ones never do.
	if ValidatePassword("marta-marta-m", "bob") != nil || ValidatePassword("marta-marta-m", "Marta") == nil || ValidatePassword("so many odd ants", "so") != nil {
		t.Error("the username is not treated as expected")
	}
}

// Passwords from a password manager must never be refused.
func TestRandomPasswordsPass(t *testing.T) {
	for _, letters := range []string{"abcdefghijklmnopqrstuvwxyz", "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&*", "0123456789abcdef"} {
		for range 20_000 {
			b := make([]byte, 16)
			rand.Read(b)
			for i := range b {
				b[i] = letters[int(b[i])%len(letters)]
			}
			if err := ValidatePassword(string(b), "marta"); err != nil {
				t.Fatalf("%q: %v", b, err)
			}
		}
	}
}
