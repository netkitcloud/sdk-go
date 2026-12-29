package common

import (
	"regexp"
	"testing"
)

func TestSignatureEqual(t *testing.T) {
	for _, test := range []struct {
		name, expected, actual string
		want                   bool
	}{
		{name: "equal", expected: "abcd", actual: "abcd", want: true},
		{name: "different", expected: "abcd", actual: "abce", want: false},
		{name: "different length", expected: "abcd", actual: "abc", want: false},
		{name: "empty", expected: "", actual: "", want: true},
		{name: "empty and nonempty", expected: "", actual: "a", want: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := SignatureEqual(test.expected, test.actual); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestSignatureStringGoldenVector(t *testing.T) {
	got := SignatureString("/app/users/a/b&x-n-ts=1735689600&x-n-nonce=00112233445566778899aabbccddeeff", []byte("secret-key"))
	if len(got) != 64 || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(got) {
		t.Fatalf("signature = %q", got)
	}
	if got != "aa47cb295dcf57cd62908086aaf8e00db6779f79582e25378553cdd17d1e9df4" {
		t.Fatalf("unexpected golden signature %s", got)
	}
}
