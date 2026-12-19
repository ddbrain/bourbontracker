package tracker

import (
	"fmt"
	"io"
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
