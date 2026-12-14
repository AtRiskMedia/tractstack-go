// Package emailoutbox defines the durable outbox row that carries one email from the
// request that wants it sent to the worker that sends it.
package emailoutbox

import "time"

// Message statuses. The worker picks up pending and retry rows whose next_run_at has
// come; sent and failed are final.
const (
	StatusPending = "pending"
	StatusSending = "sending"
	StatusRetry   = "retry"
	StatusSent    = "sent"
	StatusFailed  = "failed"
)

// Message is one row of email_outbox. Data holds the template variables; it is emptied
// once the message is sent, so no reset link or token outlives the send.
type Message struct {
	ID           string
	Category     string
	TemplateName string
	Recipients   []string
	Data         map[string]any
	Status       string
	Attempts     int
	NextRunAt    time.Time
	ClaimedAt    *time.Time
	SentAt       *time.Time
	LastError    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ReplyToKey is the Data key that carries the address a reply goes to, so the outbox
// needs no column of its own for it. It is emptied with the rest of Data once sent.
const ReplyToKey = "_replyTo"

// ReplyTo returns the address a reply goes to, or "" when the message names none.
func (m *Message) ReplyTo() string {
	replyTo, _ := m.Data[ReplyToKey].(string)
	return replyTo
}
