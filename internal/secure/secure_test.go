package secure

import (
	"strings"
	"testing"
	"time"
)

func TestTOTPGenerationValidationAndReplayWindow(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil || len(secret) < 16 {
		t.Fatalf("secret = %q err=%v", secret, err)
	}
	base := time.Unix(1_800_000_000, 0).UTC()
	step := uint64(base.Unix() / 30)
	code, err := totpCode(secret, step)
	if err != nil || len(code) != 6 {
		t.Fatalf("code = %q err=%v", code, err)
	}
	if gotStep, ok := ValidateTOTP(secret, code, base); !ok || gotStep != step {
		t.Fatalf("valid code rejected: ok=%v step=%d want=%d", ok, gotStep, step)
	}
	// One step of skew is accepted in either direction.
	if _, ok := ValidateTOTP(secret, code, base.Add(30*time.Second)); !ok {
		t.Fatal("code not accepted at +30s skew")
	}
	if _, ok := ValidateTOTP(secret, code, base.Add(-30*time.Second)); !ok {
		t.Fatal("code not accepted at -30s skew")
	}
	if _, ok := ValidateTOTP(secret, code, base.Add(90*time.Second)); ok {
		t.Fatal("expired code accepted outside tolerance")
	}
	if _, ok := ValidateTOTP(secret, "000000", base); ok && code != "000000" {
		t.Fatal("wrong code accepted")
	}
	if _, ok := ValidateTOTP(secret, "12345", base); ok {
		t.Fatal("short code accepted")
	}
	// Different secrets produce different codes (overwhelmingly likely).
	other, _ := GenerateTOTPSecret()
	otherCode, _ := totpCode(other, step)
	if otherCode == code && secret != other {
		// 1 in a million; regenerate once to avoid flake.
		other, _ = GenerateTOTPSecret()
		otherCode, _ = totpCode(other, step)
	}
	if otherCode == code && other != secret {
		t.Fatal("two secrets produced the same code")
	}
	u := TOTPAuthURL("BlackBox", "admin", secret)
	if !strings.HasPrefix(u, "otpauth://totp/") || !strings.Contains(u, "secret="+secret) || !strings.Contains(u, "issuer=BlackBox") {
		t.Fatalf("auth url = %s", u)
	}
}

func TestSecretBoxKeyFileAndWrongKey(t *testing.T) {
	dir := t.TempDir()
	box, err := LoadOrCreateSecretBox(dir + "/secret.key")
	if err != nil {
		t.Fatal(err)
	}
	ct, err := box.Encrypt("token-value")
	if err != nil || ct == "token-value" {
		t.Fatalf("encrypt = %q err=%v", ct, err)
	}
	// Loading the same key file decrypts.
	box2, err := LoadOrCreateSecretBox(dir + "/secret.key")
	if err != nil {
		t.Fatal(err)
	}
	pt, err := box2.Decrypt(ct)
	if err != nil || pt != "token-value" {
		t.Fatalf("decrypt = %q err=%v", pt, err)
	}
	// A different key cannot decrypt.
	other, _ := LoadOrCreateSecretBox(dir + "/other.key")
	if _, err := other.Decrypt(ct); err == nil {
		t.Fatal("decrypt with wrong key succeeded")
	}
	if enc, err := box.Encrypt(""); err != nil || enc != "" {
		t.Fatalf("empty encrypt = %q err=%v", enc, err)
	}
	if pt, err := box.Decrypt(""); err != nil || pt != "" {
		t.Fatalf("empty decrypt = %q err=%v", pt, err)
	}
}

func TestVerificationPhraseStability(t *testing.T) {
	a := VerificationPhrase("invite|fingerprint")
	b := VerificationPhrase("invite|fingerprint")
	c := VerificationPhrase("invite|other")
	if a != b {
		t.Fatalf("phrase not deterministic: %q vs %q", a, b)
	}
	if a == c {
		t.Fatal("different seeds produced same phrase")
	}
	if parts := strings.Split(a, "-"); len(parts) != 3 || len(parts[2]) != 4 {
		t.Fatalf("phrase format = %q", a)
	}
}

func TestTokenHashingAndConstantTimeCompare(t *testing.T) {
	tok, err := Token(24)
	if err != nil || len(tok) < 24 {
		t.Fatalf("token = %q err=%v", tok, err)
	}
	h := HashToken(tok)
	if h == tok || len(h) != 64 {
		t.Fatalf("hash = %q", h)
	}
	if HashToken(tok) != h {
		t.Fatal("hash not deterministic")
	}
	if !ConstantTimeEqual(tok, tok) || ConstantTimeEqual(tok, tok+"x") {
		t.Fatal("constant time compare wrong")
	}
	if Prefix(tok) == tok {
		t.Fatal("prefix leaked full token")
	}
}
