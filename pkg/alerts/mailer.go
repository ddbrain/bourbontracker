package alerts

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	htmltemplate "html/template"
	"log"
	"os"
	texttemplate "text/template"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
	"github.com/mailgun/mailgun-go/v4"
)

//go:embed templates/*.html templates/*.txt
var templateFS embed.FS

// Mailer handles sending email alerts via Mailgun
type Mailer struct {
	mg        *mailgun.MailgunImpl
	fromEmail string
	fromName  string
	htmlTmpl  *htmltemplate.Template
	textTmpl  *texttemplate.Template
}

// EmailData represents the data passed to email templates
type EmailData struct {
	SubscriberID string
	TotalChanges int
	Items        []tracker.InventoryItem
	Timestamp    string
}

// NewMailer creates a new Mailer instance using Mailgun
func NewMailer(fromEmail, fromName string) (*Mailer, error) {
	// Load Mailgun config from environment
	mailgunDomain := os.Getenv("MAILGUN_DOMAIN")
	mailgunAPIKey := os.Getenv("MAILGUN_API_KEY")

	if mailgunDomain == "" || mailgunAPIKey == "" {
		return nil, fmt.Errorf("Mailgun configuration missing (MAILGUN_DOMAIN and MAILGUN_API_KEY required)")
	}

	// Initialize Mailgun client
	mg := mailgun.NewMailgun(mailgunDomain, mailgunAPIKey)

	htmlTmpl, textTmpl, err := loadTemplates()
	if err != nil {
		return nil, err
	}

	// Use default sender if fromEmail not specified
	if fromEmail == "" {
		fromEmail = fmt.Sprintf("postmaster@%s", mailgunDomain)
	}

	return &Mailer{
		mg:        mg,
		fromEmail: fromEmail,
		fromName:  fromName,
		htmlTmpl:  htmlTmpl,
		textTmpl:  textTmpl,
	}, nil
}

// SendAlert sends an alert email to a subscriber via Mailgun
func (m *Mailer) SendAlert(subscriber Subscriber, items []tracker.InventoryItem) error {
	if len(items) == 0 {
		return nil // Nothing to send
	}

	// Prepare template data
	data := EmailData{
		SubscriberID: subscriber.ID,
		TotalChanges: len(items),
		Items:        items,
		Timestamp:    time.Now().Format(time.RFC1123),
	}

	htmlBody, textBody, err := renderBodies(m.htmlTmpl, m.textTmpl, data)
	if err != nil {
		return err
	}

	// Build email subject
	subject := fmt.Sprintf("Cask Watch Alert: %d New Allocation Item%s",
		len(items), pluralize(len(items)))

	// Send via Mailgun
	if err := m.send(subscriber.Email, subject, htmlBody, textBody); err != nil {
		return fmt.Errorf("failed to send email: %w", redactEmail(err, subscriber.Email))
	}

	log.Printf("Sent alert to subscriber %s (%d items)", subscriber.ID, len(items))
	return nil
}

// SendAlertBatch sends alerts to multiple subscribers with rate limiting
func (m *Mailer) SendAlertBatch(subscribers []Subscriber, itemsPerSubscriber map[string][]tracker.InventoryItem) error {
	sentCount := 0
	errorCount := 0

	for _, sub := range subscribers {
		items, ok := itemsPerSubscriber[sub.ID]
		if !ok || len(items) == 0 {
			continue // No items for this subscriber
		}

		if err := m.SendAlert(sub, items); err != nil {
			log.Printf("ERROR: Failed to send alert to subscriber %s: %v", sub.ID, err)
			errorCount++
			continue
		}

		sentCount++

		// Rate limiting: small delay between emails to respect Mailgun limits
		// Mailgun sandbox: 300 emails/day, production varies by plan
		if sentCount < len(subscribers) {
			time.Sleep(500 * time.Millisecond)
		}
	}

	log.Printf("Alert batch complete: %d sent, %d errors", sentCount, errorCount)

	if errorCount > 0 {
		return fmt.Errorf("%d email(s) failed to send", errorCount)
	}

	return nil
}

// send sends an email via Mailgun API
func (m *Mailer) send(to, subject, htmlBody, textBody string) error {
	// Build from address with name if provided
	from := m.fromEmail
	if m.fromName != "" {
		from = fmt.Sprintf("%s <%s>", m.fromName, m.fromEmail)
	}

	// Create Mailgun message with both HTML and text parts
	message := m.mg.NewMessage(from, subject, textBody, to)
	message.SetHtml(htmlBody)

	// Send with 30 second timeout
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*30)
	defer cancel()

	_, id, err := m.mg.Send(ctx, message)
	if err != nil {
		return err
	}

	log.Printf("Mailgun message sent with ID: %s", id)
	return nil
}

// pluralize returns "s" if count != 1, otherwise empty string
func pluralize(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

// loadTemplates parses the embedded email templates. The HTML part uses
// html/template, which escapes inventory fields for an HTML context. The
// plain-text part uses text/template: it is never rendered as HTML, and HTML
// escaping there would show product names like "Blanton's" as "Blanton&#39;s".
func loadTemplates() (*htmltemplate.Template, *texttemplate.Template, error) {
	htmlTmpl, err := htmltemplate.ParseFS(templateFS, "templates/new_allocations.html")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load HTML template: %w", err)
	}
	textTmpl, err := texttemplate.ParseFS(templateFS, "templates/new_allocations.txt")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to load text template: %w", err)
	}
	return htmlTmpl, textTmpl, nil
}

// renderBodies renders the HTML and plain-text bodies of an alert email.
func renderBodies(htmlTmpl *htmltemplate.Template, textTmpl *texttemplate.Template, data EmailData) (string, string, error) {
	var htmlBody, textBody bytes.Buffer
	if err := htmlTmpl.Execute(&htmlBody, data); err != nil {
		return "", "", fmt.Errorf("failed to render HTML template: %w", err)
	}
	if err := textTmpl.Execute(&textBody, data); err != nil {
		return "", "", fmt.Errorf("failed to render text template: %w", err)
	}
	return htmlBody.String(), textBody.String(), nil
}
