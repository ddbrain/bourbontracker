package tracker

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Response size limits for upstream sites. Real responses are far smaller
// (VA ABC JSON and Wake search pages are kilobytes; the NC stock page is a few
// megabytes), so these only stop a broken or hostile server from exhausting memory.
const (
	MaxAPIResponseBytes  int64 = 10 << 20 // 10 MiB
	MaxPageResponseBytes int64 = 64 << 20 // 64 MiB
)

// ReadLimited reads r to EOF, returning an error instead of a truncated body
// if it is longer than max bytes.
func ReadLimited(r io.Reader, max int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > max {
		return nil, fmt.Errorf("response exceeds %d byte limit", max)
	}
	return body, nil
}

// maxRedirects caps redirect chains from upstream sites.
const maxRedirects = 5

// NewHTTPClient returns a client for querying an untrusted upstream site.
// It follows redirects only to https URLs on the original host, so a
// compromised or spoofed upstream cannot bounce the tracker to internal
// addresses (such as cloud metadata endpoints) or downgrade it to plain http.
// Transport is left nil so http.DefaultTransport (and test stubs of it) apply.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: sameHostHTTPSRedirect}
}

func sameHostHTTPSRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("stopped after too many redirects")
	}
	if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		// %q escapes control characters, so a hostile Location header cannot inject into logs.
		return fmt.Errorf("refusing redirect from %s to %q", via[0].URL.Host, req.URL.Scheme+"://"+req.URL.Host)
	}
	return nil
}
