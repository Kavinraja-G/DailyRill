package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// SecretKey locks what the database must not hold readably. It is kept outside
// the database, so that a stolen copy of that is not enough.
type SecretKey struct{ aead cipher.AEAD }

const (
	minKeyLen   = 32
	lockVersion = "1:"
)

var ErrWrongKey = errors.New("the secret key is not the one this was locked with")

func NewSecretKey(text string) (*SecretKey, error) {
	if text = strings.TrimSpace(text); len(text) < minKeyLen {
		return nil, fmt.Errorf("the secret key must have at least %d characters", minKeyLen)
	}
	key, err := hkdf.Key(sha256.New, []byte(text), nil, "dailyrill secrets", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return &SecretKey{aead}, err
}

// LoadSecretKey reads the key in a file, which it makes if there is none.
func LoadSecretKey(path string) (*SecretKey, error) {
	text, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		text = []byte(rand.Text() + rand.Text() + "\n")
		err = writeNew(path, text)
	}
	if err != nil {
		return nil, err
	}
	key, err := NewSecretKey(string(text))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

// Lock returns secret in a form that only Unlock can read, and only for the same
// purpose. That way, what belongs to one user cannot be moved to another.
func (k *SecretKey) Lock(secret []byte, purpose string) string {
	return lockVersion + base64.RawStdEncoding.EncodeToString(k.aead.Seal(nil, nil, secret, []byte(purpose)))
}

// LockApp and UnlockApp are for the secret of a user's authenticator app.
func (k *SecretKey) LockApp(secret []byte, userID int64) string {
	return k.Lock(secret, appPurpose(userID))
}

func (k *SecretKey) UnlockApp(locked string, userID int64) ([]byte, error) {
	return k.Unlock(locked, appPurpose(userID))
}

func appPurpose(userID int64) string { return "app of user " + strconv.FormatInt(userID, 10) }

func (k *SecretKey) Unlock(locked, purpose string) ([]byte, error) {
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(locked, lockVersion))
	if err != nil || !strings.HasPrefix(locked, lockVersion) {
		return nil, ErrWrongKey
	}
	secret, err := k.aead.Open(nil, nil, data, []byte(purpose))
	if err != nil {
		return nil, ErrWrongKey
	}
	return secret, nil
}
