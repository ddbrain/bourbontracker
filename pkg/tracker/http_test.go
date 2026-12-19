package tracker

import (
	"net/http"
	"strings"
	"testing"
	"time"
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

func TestHTTPClientRedirectPolicy(t *testing.T) {
	client := NewHTTPClient(time.Second)
	origin := mustRequest(t, "https://wakeabc.com/search-results")
	for _, tc := range []struct {
		target string
		allow  bool
	}{
		{"https://wakeabc.com/search-results?page=2", true},
		{"https://WAKEABC.com/other", true},
		{"http://wakeabc.com/search-results", false},
		{"https://169.254.169.254/latest/meta-data/", false},
		{"https://wakeabc.com.attacker.example/", false},
		{"https://localhost/", false},
	} {
		err := client.CheckRedirect(mustRequest(t, tc.target), []*http.Request{origin})
		if (err == nil) != tc.allow {
			t.Errorf("redirect to %s: allowed=%v, want %v (err=%v)", tc.target, err == nil, tc.allow, err)
		}
	}
	via := make([]*http.Request, maxRedirects)
	for i := range via {
		via[i] = origin
	}
	if client.CheckRedirect(mustRequest(t, "https://wakeabc.com/"), via) == nil {
		t.Error("redirect chain longer than the limit was followed")
	}
}

func mustRequest(t *testing.T, rawURL string) *http.Request {
	t.Helper()
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}
