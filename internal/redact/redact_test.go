package redact

import (
	"strings"
	"testing"
)

func TestTextRedactsKnownSecrets(t *testing.T) {
	input := strings.Join([]string{
		"OPENROUTER_API_KEY=sk-or-v1-abcdefghijklmnopqrstuvwxyz",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
		"github ghp_abcdefghijklmnopqrstuvwxyz123456",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nsecret\n-----END OPENSSH PRIVATE KEY-----",
	}, "\n")
	out, err := Text(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{
		"sk-or-v1-abcdefghijklmnopqrstuvwxyz",
		"abcdefghijklmnopqrstuvwxyz123456",
		"secret\n-----END",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("redacted output leaked %q: %s", leaked, out)
		}
	}
	if !strings.Contains(out, "[REDACTED_SECRET]") || !strings.Contains(out, "[REDACTED_GITHUB_TOKEN]") {
		t.Fatalf("missing redaction markers: %s", out)
	}
}
