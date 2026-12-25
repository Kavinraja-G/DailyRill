// Package auth holds password hashing, session tokens, login throttling and OpenID Connect sign-in.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory  = 19456
	argonTime    = 2
	argonThreads = 1
	saltLen      = 16
	keyLen       = 32

	// Upper bounds on parameters read from a stored hash, so a bad row cannot exhaust memory or CPU.
	maxMemory  = 64 * 1024
	maxTime    = 10
	maxThreads = 4

	minPasswordLen = 12
	maxPasswordLen = 256
	minEffort      = 8
)

// dummyHash is verified for unknown users so they take as long as known ones.
var dummyHash = encodeHash(argonMemory, argonTime, argonThreads, make([]byte, saltLen), make([]byte, keyLen))

var hashSlots = make(chan struct{}, 2)

var errBadHash = errors.New("auth: malformed password hash")

func HashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: generate salt: %w", err)
	}
	key, err := deriveKey(ctx, password, salt, argonTime, argonMemory, argonThreads, keyLen)
	if err != nil {
		return "", err
	}
	return encodeHash(argonMemory, argonTime, argonThreads, salt, key), nil
}

func VerifyPassword(ctx context.Context, hash, password string) (bool, error) {
	unknown := hash == ""
	if unknown {
		hash = dummyHash
	}
	p, err := parseHash(hash)
	if err != nil {
		return false, err
	}
	key, err := deriveKey(ctx, password, p.salt, p.time, p.memory, p.threads, uint32(len(p.key)))
	if err != nil {
		return false, err
	}
	match := subtle.ConstantTimeCompare(key, p.key) == 1
	return match && !unknown, nil
}

// ValidatePassword checks a password that someone chooses. There are no rules
// about capitals, digits or signs, because they mostly lead to "Password1!".
func ValidatePassword(password, username string) error {
	n := utf8.RuneCountInString(password)
	if n < minPasswordLen {
		return fmt.Errorf("Password must be at least %d characters long.", minPasswordLen)
	}
	if n > maxPasswordLen {
		return fmt.Errorf("Password must be at most %d characters long.", maxPasswordLen)
	}
	if effort(password, username) < minEffort {
		return errors.New("This password is easy to guess. Try a few words that have nothing to do with you or with each other.")
	}
	return nil
}

func deriveKey(ctx context.Context, password string, salt []byte, time, memory uint32, threads uint8, length uint32) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case hashSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(password), salt, time, memory, threads, length), nil
}

func encodeHash(memory, time uint32, threads uint8, salt, key []byte) string {
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memory, time, threads, b64.EncodeToString(salt), b64.EncodeToString(key))
}

type hashParams struct {
	memory, time uint32
	threads      uint8
	salt, key    []byte
}

func parseHash(hash string) (hashParams, error) {
	var p hashParams
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return p, errBadHash
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.time, &p.threads); err != nil {
		return p, errBadHash
	}
	// Sscanf ignores trailing input, so require the canonical form.
	if parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", p.memory, p.time, p.threads) {
		return p, errBadHash
	}
	if p.time < 1 || p.time > maxTime || p.threads < 1 || p.threads > maxThreads ||
		p.memory < 8*uint32(p.threads) || p.memory > maxMemory {
		return p, errBadHash
	}
	var err error
	if p.salt, err = base64.RawStdEncoding.DecodeString(parts[4]); err != nil || len(p.salt) < 8 || len(p.salt) > 64 {
		return p, errBadHash
	}
	if p.key, err = base64.RawStdEncoding.DecodeString(parts[5]); err != nil || len(p.key) < 16 || len(p.key) > 64 {
		return p, errBadHash
	}
	return p, nil
}
