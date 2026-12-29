package secure

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// GenerateTOTPSecret returns a random base32 TOTP secret.
func GenerateTOTPSecret() (string, error) {
	b, err := RandomBytes(20)
	if err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}

func totpCode(secret string, step uint64) (string, error) {
	norm := strings.ToUpper(strings.TrimSpace(secret))
	if pad := len(norm) % 8; pad != 0 {
		norm += strings.Repeat("=", 8-pad)
	}
	key, err := base32.StdEncoding.DecodeString(norm)
	if err != nil {
		return "", err
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], step)
	mac := hmac.New(sha1.New, key)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) | (uint32(sum[offset+1]) << 16) | (uint32(sum[offset+2]) << 8) | uint32(sum[offset+3])
	return fmt.Sprintf("%06d", code%1000000), nil
}

// ValidateTOTP verifies a 6-digit code allowing one time step of clock skew.
// It returns the matched step so callers can reject replay.
func ValidateTOTP(secret, code string, now time.Time) (uint64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return 0, false
	}
	step := uint64(now.Unix() / 30)
	for _, delta := range []int64{0, -1, 1} {
		s := uint64(int64(step) + delta)
		want, err := totpCode(secret, s)
		if err != nil {
			return 0, false
		}
		if ConstantTimeEqual(want, code) {
			return s, true
		}
	}
	return 0, false
}

// TOTPAuthURL returns an otpauth:// provisioning URI.
func TOTPAuthURL(issuer, account, secret string) string {
	issuer = strings.TrimSpace(issuer)
	account = strings.TrimSpace(account)
	label := account
	if issuer != "" {
		label = issuer + ":" + account
	}
	return fmt.Sprintf("otpauth://totp/%s?secret=%s&issuer=%s&digits=6&period=30", url.PathEscape(label), url.QueryEscape(secret), url.QueryEscape(issuer))
}
