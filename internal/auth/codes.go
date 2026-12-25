package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Codes of authenticator apps, as in RFC 6238: phone and server calculate them
// from the same secret and the time.
const (
	appPeriod    = 30 * time.Second
	appSecretLen = 20
)

func NewAppSecret() []byte {
	b := make([]byte, appSecretLen)
	rand.Read(b)
	return b
}

// AppStep numbers the half minutes. Each has its own code.
func AppStep(at time.Time) int64 { return at.Unix() / int64(appPeriod/time.Second) }

func AppCode(secret []byte, step int64) string {
	// SHA-1 is what all apps support. HMAC does not need it to be free of collisions.
	mac := hmac.New(sha1.New, secret)
	binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	n := binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0xF:]) & 0x7FFFFFFF
	return fmt.Sprintf("%06d", n%1_000_000)
}

// CheckAppCode returns the time step that a code belongs to. One step early or
// late is fine, because clocks differ. The caller has to make sure that no step
// is used twice.
func CheckAppCode(secret []byte, code string, now time.Time) (step int64, ok bool) {
	code = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, code)
	for at := AppStep(now) - 1; at <= AppStep(now)+1; at++ {
		if subtle.ConstantTimeCompare([]byte(AppCode(secret, at)), []byte(code)) == 1 {
			step, ok = at, true
		}
	}
	return step, ok
}

var appBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// AppSecretText is the secret for typing it into an app.
func AppSecretText(secret []byte) string { return appBase32.EncodeToString(secret) }

// AppURL is what the QR code for an app says.
func AppURL(secret []byte, issuer, account string) string {
	q := url.Values{"secret": {AppSecretText(secret)}, "issuer": {issuer}}
	// Some apps show a plus sign where the query has one for a space.
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

const (
	recoveryCodes = 10
	// 32 characters that are hard to mix up, so each stands for 5 bits.
	recoveryAlphabet = "0123456789abcdefghjkmnpqrstvwxyz"
)

// NewRecoveryCodes returns codes of 80 random bits for the user, and what to store.
func NewRecoveryCodes() (codes, hashes []string) {
	for range recoveryCodes {
		b := make([]byte, 16)
		rand.Read(b)
		var code strings.Builder
		for i, c := range b {
			if i > 0 && i%4 == 0 {
				code.WriteByte('-')
			}
			code.WriteByte(recoveryAlphabet[c%32])
		}
		codes = append(codes, code.String())
		hashes = append(hashes, HashRecoveryCode(code.String()))
	}
	return codes, hashes
}

// HashRecoveryCode forgives how a code is typed. The codes are random enough
// that a fast checksum is safe.
func HashRecoveryCode(code string) string {
	code = strings.Map(func(r rune) rune {
		switch r {
		case 'o':
			return '0'
		case 'i', 'l':
			return '1'
		}
		if strings.ContainsRune(recoveryAlphabet, r) {
			return r
		}
		return -1
	}, strings.ToLower(code))
	sum := sha256.Sum256([]byte("dailyrill recovery " + code))
	return hex.EncodeToString(sum[:])
}
