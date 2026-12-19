package alerts

import (
	"errors"
	"strings"
	"testing"
)

func TestMaskEmail(t *testing.T) {
	for in, want := range map[string]string{
		"jane@example.com": "j***@***",
		"é@example.com":    "é***@***",
		"":                 "***",
		"not-an-address":   "n***@***",
	} {
		if got := MaskEmail(in); got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRedactEmail(t *testing.T) {
	err := redactEmail(errors.New(`mailgun: 400 "to" parameter is not valid: Jane@Example.com; jane@example.com`), "jane@example.com")
	if strings.Contains(strings.ToLower(err.Error()), "example.com") {
		t.Fatalf("address not redacted: %v", err)
	}
	if redactEmail(nil, "jane@example.com") != nil {
		t.Fatal("nil error changed")
	}
}

func TestConfigValidationDoesNotLeakEmail(t *testing.T) {
	err := validateEmail("jane.doe@example")
	if err == nil || strings.Contains(err.Error(), "jane.doe") {
		t.Fatalf("validation error leaks the address: %v", err)
	}
}
