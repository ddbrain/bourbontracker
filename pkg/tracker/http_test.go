package tracker

import (
	"strings"
	"testing"
)

func TestReadLimited(t *testing.T) {
	body, err := ReadLimited(strings.NewReader("12345"), 5)
	if err != nil || string(body) != "12345" {
		t.Fatalf("body at the limit: got %q, %v", body, err)
	}
	if _, err := ReadLimited(strings.NewReader("123456"), 5); err == nil {
		t.Fatal("body over the limit was accepted")
	}
}
