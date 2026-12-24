package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"testing"
)

func TestToken(t *testing.T) {
	token, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(token); err != nil || len(raw) != 32 {
		t.Fatalf("bad token: %d bytes, %v", len(raw), err)
	}
	sum := sha256.Sum256([]byte(token))
	if !bytes.Equal(hash, sum[:]) || !bytes.Equal(HashToken(token), hash) {
		t.Fatal("hash mismatch")
	}
	if other, _, _ := NewToken(); other == token {
		t.Fatal("tokens repeat")
	}
}
