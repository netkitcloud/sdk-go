package nauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

func GenerateCodeVerifier() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func CodeChallengeS256(codeVerifier string) (string, error) {
	if err := validateCodeVerifier(codeVerifier); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(codeVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func validateCodeVerifier(v string) error {
	if len(v) < 43 || len(v) > 128 {
		return errors.New("code_verifier length must be between 43 and 128 characters")
	}
	if !isBase64URLUnreserved(v) {
		return errors.New("code_verifier contains characters outside RFC 7636 charset")
	}
	return nil
}

func isBase64URLUnreserved(v string) bool {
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
