package logging

import (
	"strings"
	"testing"
)

func TestRedactBearerToken(t *testing.T) {
	in := "calling upstream with Bearer sk-or-v1-abcdef0123456789"
	got := Redact(in)
	if got == in {
		t.Fatal("expected bearer token to be redacted")
	}
	if want := "Bearer [REDACTED]"; !strings.Contains(got, want) {
		t.Fatalf("Redact() = %q, want it to contain %q", got, want)
	}
}

func TestRedactAPIKeyShape(t *testing.T) {
	in := `{"api_key":"sk-abcdefghijklmnop"}`
	got := Redact(in)
	if strings.Contains(got, "sk-abcdefghijklmnop") {
		t.Fatalf("Redact() leaked the key: %q", got)
	}
}

func TestRedactLeavesPlainTextAlone(t *testing.T) {
	in := "request completed in 42ms"
	if got := Redact(in); got != in {
		t.Fatalf("Redact() = %q, want unchanged %q", got, in)
	}
}
