package nauth

import (
	"strings"
	"testing"
)

const rfc7636Verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
const rfc7636Challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"

func TestPKCE_RFC7636Vector(t *testing.T) {
	got, err := CodeChallengeS256(rfc7636Verifier)
	if err != nil {
		t.Fatalf("CodeChallengeS256 valid verifier failed: %v", err)
	}
	if got != rfc7636Challenge {
		t.Fatalf("challenge = %q, want %q", got, rfc7636Challenge)
	}
}

func TestPKCE_GenerateCodeVerifier(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		v, err := GenerateCodeVerifier()
		if err != nil {
			t.Fatal(err)
		}
		if len(v) < 43 || len(v) > 128 || len(v) != 43 {
			t.Fatalf("verifier length = %d, want 43", len(v))
		}
		if !isRFC7636Charset(v) || strings.ContainsAny(v, "=+ \t\r\n") {
			t.Fatalf("verifier has invalid characters: %q", v)
		}
		if seen[v] {
			t.Fatalf("duplicate verifier generated: %q", v)
		}
		seen[v] = true
	}
}

func TestCodeChallengeS256_Validation(t *testing.T) {
	valid43Dot := strings.Repeat("a", 41) + ".~"
	valid128 := strings.Repeat("A", 128)
	for _, v := range []string{valid43Dot, valid128, rfc7636Verifier} {
		c, err := CodeChallengeS256(v)
		if err != nil || len(c) != 43 || strings.Contains(c, "=") {
			t.Fatalf("expected valid challenge for len=%d, got (%q, %v)", len(v), c, err)
		}
	}
	invalid := []string{
		"", strings.Repeat("a", 42), strings.Repeat("a", 129),
		strings.Repeat("a", 40) + " !",
		strings.Repeat("a", 42) + "+",
		strings.Repeat("a", 42) + "=",
		strings.Repeat("a", 40) + "\tbc",
		strings.Repeat("a", 42) + "中",
	}
	for _, v := range invalid {
		if _, err := CodeChallengeS256(v); err == nil {
			t.Fatalf("expected error for invalid verifier (len=%d): %q", len(v), v)
		}
	}
}

func isRFC7636Charset(v string) bool {
	for i := 0; i < len(v); i++ {
		b := v[i]
		ok := (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') ||
			b == '-' || b == '.' || b == '_' || b == '~'
		if !ok {
			return false
		}
	}
	return true
}
