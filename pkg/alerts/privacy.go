package alerts

import (
	"errors"
	"regexp"
	"strings"
)

// Alert runs log to GitHub Actions, whose logs are public on a public
// repository. Log subscribers by ID and never print a full email address.

// MaskEmail returns a form of an address that is safe to log: only its first
// character is kept, e.g. "jane@example.com" becomes "j***@***".
func MaskEmail(email string) string {
	if email == "" {
		return "***"
	}
	return string([]rune(email)[:1]) + "***@***"
}

// redactEmail removes every occurrence of email (case-insensitively) from an
// error's message, such as a Mailgun API error that echoes the recipient.
func redactEmail(err error, email string) error {
	if err == nil || email == "" || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(email)) {
		return err
	}
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(email))
	return errors.New(re.ReplaceAllLiteralString(err.Error(), MaskEmail(email)))
}
