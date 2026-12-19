package pricelist

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// DefaultRareNamesFile is the rare-name rules file va-products reads.
const DefaultRareNamesFile = "rare-names.txt"

const (
	maxRareFileBytes = 64 << 10
	maxRareRules     = 1000
	maxRareRuneLen   = 200
)

// RareRules flag products as rare by name. Each rule is a list of terms that
// must all appear in the name. Matching ignores case, spaces and punctuation,
// so "E H Taylor", "E. H. Taylor" and "EH Taylor" are the same.
type RareRules struct {
	rules [][]string
}

// Len returns the number of rules.
func (r RareRules) Len() int { return len(r.rules) }

// Match reports whether name matches any rule.
func (r RareRules) Match(name string) bool {
	n := squash(name)
	if n == "" {
		return false
	}
	for _, terms := range r.rules {
		all := true
		for _, t := range terms {
			if !strings.Contains(n, t) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// ParseRareRules reads one rule per line. Terms in a rule are separated by
// "+" ("Four Roses + Limited Edition"); "#" starts a comment.
func ParseRareRules(data []byte) (RareRules, error) {
	var r RareRules
	sc := bufio.NewScanner(bytes.NewReader(data))
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		if i := strings.IndexByte(text, '#'); i >= 0 {
			text = text[:i]
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if len([]rune(text)) > maxRareRuneLen {
			return RareRules{}, fmt.Errorf("line %d: rule longer than %d characters", line, maxRareRuneLen)
		}
		var terms []string
		for _, t := range strings.Split(text, "+") {
			if t = squash(t); t != "" {
				terms = append(terms, t)
			}
		}
		if len(terms) == 0 {
			return RareRules{}, fmt.Errorf("line %d: rule %q has no letters or digits", line, text)
		}
		if len(r.rules) == maxRareRules {
			return RareRules{}, fmt.Errorf("more than %d rules", maxRareRules)
		}
		r.rules = append(r.rules, terms)
	}
	return r, sc.Err()
}

// LoadRareRules reads a rules file. A missing file means no rules.
func LoadRareRules(path string) (RareRules, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return RareRules{}, nil
	}
	if err != nil {
		return RareRules{}, err
	}
	defer f.Close()
	data, err := tracker.ReadLimited(f, maxRareFileBytes)
	if err != nil {
		return RareRules{}, fmt.Errorf("reading %s: %w", path, err)
	}
	r, err := ParseRareRules(data)
	if err != nil {
		return RareRules{}, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// squash lowercases s and keeps only letters and digits.
func squash(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			b.WriteRune(c)
		}
	}
	return b.String()
}
