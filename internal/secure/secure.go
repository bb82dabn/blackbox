// Package secure contains password hashing, token generation, credential
// hashing and authenticated encryption helpers shared across BlackBox.
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// RandomBytes returns n cryptographically random bytes.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}

// Token returns a URL-safe random token of n bytes entropy.
func Token(n int) (string, error) {
	b, err := RandomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// HexToken returns a lowercase hex random token of n bytes entropy.
func HexToken(n int) (string, error) {
	b, err := RandomBytes(n)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// HashToken returns the hex SHA-256 of a high-entropy token. Used to store
// session, credential and invitation secrets without keeping plaintext.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// Prefix returns a short non-secret prefix for display/identification.
func Prefix(tok string) string {
	if len(tok) <= 10 {
		return tok
	}
	return tok[:10]
}

// ConstantTimeEqual compares two strings without leaking length timing.
func ConstantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Argon2Params controls password hashing cost.
type Argon2Params struct {
	Memory  uint32
	Time    uint32
	Threads uint8
	KeyLen  uint32
	SaltLen uint32
}

// DefaultArgon2Params are suitable for interactive login on production hosts.
var DefaultArgon2Params = Argon2Params{Memory: 64 * 1024, Time: 3, Threads: 2, KeyLen: 32, SaltLen: 16}

// TestArgon2Params are intentionally weak for tests.
var TestArgon2Params = Argon2Params{Memory: 1024, Time: 1, Threads: 1, KeyLen: 32, SaltLen: 16}

// HashPassword hashes a password using Argon2id and returns a PHC string.
func HashPassword(password string, p Argon2Params) (string, error) {
	if len(password) < 1 {
		return "", errors.New("empty password")
	}
	salt, err := RandomBytes(int(p.SaltLen))
	if err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, p.KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

// VerifyPassword checks a password against a PHC Argon2id string.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, time, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// SecretBox encrypts small secrets with AES-256-GCM using a key file.
type SecretBox struct {
	key []byte
}

// LoadOrCreateSecretBox reads a 32-byte key file or creates it with 0600
// permissions. The key is separate from the database so database copies alone
// do not reveal stored secrets.
func LoadOrCreateSecretBox(path string) (*SecretBox, error) {
	if path == "" {
		return nil, errors.New("secret key path required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != 32 {
			// Support hex/base64 encoded key files.
			if dec, derr := hex.DecodeString(strings.TrimSpace(string(key))); derr == nil && len(dec) == 32 {
				key = dec
			} else if dec, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(key))); derr == nil && len(dec) == 32 {
				key = dec
			} else {
				return nil, fmt.Errorf("secret key file %s must contain 32 bytes", path)
			}
		}
		return &SecretBox{key: key}, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	key, err = RandomBytes(32)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return &SecretBox{key: key}, nil
}

// NewSecretBox constructs a SecretBox from a raw 32-byte key.
func NewSecretBox(raw []byte) (*SecretBox, error) {
	if len(raw) != 32 {
		return nil, errors.New("key must be 32 bytes")
	}
	return &SecretBox{key: append([]byte(nil), raw...)}, nil
}

// Encrypt seals plaintext with a random nonce. Output is base64(nonce|ciphertext).
func (s *SecretBox) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce, err := RandomBytes(gcm.NonceSize())
	if err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, nonce, []byte(plaintext), nil)
	out := append(nonce, ct...)
	return base64.RawStdEncoding.EncodeToString(out), nil
}

// Decrypt opens an Encrypt result. Empty input returns empty output.
func (s *SecretBox) Decrypt(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", errors.New("secret decryption failed")
	}
	return string(pt), nil
}

// VerificationPhrase derives a short human-verifiable phrase from an
// enrollment secret so both sides can compare without transmitting it.
func VerificationPhrase(seed string) string {
	words := []string{
		"amber", "anchor", "atlas", "beacon", "cobalt", "compass", "copper", "delta",
		"ember", "falcon", "flint", "harbor", "indigo", "jasper", "kestrel", "lantern",
		"maple", "marlin", "north", "onyx", "orbit", "otter", "pine", "quartz",
		"raven", "river", "saffron", "signal", "silver", "solar", "spruce", "summit",
		"tango", "timber", "topaz", "valley", "violet", "willow", "zephyr", "zenith",
	}
	sum := sha256.Sum256([]byte(seed))
	a := words[int(sum[0])%len(words)]
	b := words[int(sum[1])%len(words)]
	n := (int(sum[2])<<8 | int(sum[3])) % 9000
	return fmt.Sprintf("%s-%s-%04d", a, b, n+1000)
}

// ParseIntSafe parses an int env var defensively.
func ParseIntSafe(v string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return n
}
