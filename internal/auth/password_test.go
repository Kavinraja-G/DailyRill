package auth

import (
	"context"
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
	for n, want := range map[int]bool{0: false, 9: false, 10: true, 256: true, 257: false} {
		if got := ValidatePassword(strings.Repeat("é", n)) == nil; got != want {
			t.Errorf("length %d: valid = %v", n, got)
		}
	}
}
