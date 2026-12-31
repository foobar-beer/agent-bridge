// Package wake reaches a member that has no watcher. It knows how to wake and nothing about when: the
// rules for that are in package store. A webhook is the only kind so far. Another kind adds a type, its
// fields in Method and a case in the functions of Method.
package wake

import (
	"context"
	"fmt"
	"net/http"
)

// Type is a way to wake a member. The values are stored and part of the JSON output.
type Type string

// Webhook sends an HTTPS request to an address of the member.
const Webhook Type = "webhook"

// Method is how one member is woken. It contains a secret, so it is never printed as a whole.
type Method struct {
	Type Type `json:"type"`
	// URL and Secret belong to a webhook. Whoever knows the URL has half of the access.
	URL    string `json:"url,omitempty"`
	Secret string `json:"secret,omitempty"`
	// Bearer sends the secret itself. Otherwise the request is signed and the secret stays here.
	Bearer bool `json:"bearer,omitempty"`
}

// String and GoString keep the secret out of every formatted text, also by accident.
func (m Method) String() string { return string(m.Type) + " " + m.Target() }

// GoString is what %#v prints.
func (m Method) GoString() string { return m.String() }

// Check says what is wrong with a method. The error contains neither the URL nor the secret.
func (m Method) Check() error {
	switch m.Type {
	case Webhook:
		return m.checkWebhook()
	}
	return fmt.Errorf("this version does not know the wake-up type %q", m.Type)
}

// Target names what is called, without the part that has to stay secret.
func (m Method) Target() string {
	switch m.Type {
	case Webhook:
		return m.shortURL()
	}
	return "unknown"
}

// Outcome says how far a wake-up got.
type Outcome string

// The outcomes. The values are stored.
const (
	// Accepted: the other side took it.
	Accepted Outcome = "accepted"
	// Unanswered: it was sent and no answer came. The member may have been woken.
	Unanswered Outcome = "unanswered"
	// Refused: the other side answered with an error.
	Refused Outcome = "refused"
	// Unreachable: nothing was sent.
	Unreachable Outcome = "unreachable"
)

// Sent says that the member was woken or may have been.
func (o Outcome) Sent() bool { return o == Accepted || o == Unanswered }

// Result is what a wake-up led to. Detail is for people and contains no secret.
type Result struct {
	Outcome Outcome
	Detail  string
	// Status is the HTTP status of an answer.
	Status int
}

// Denied says that the other side did not accept the signature or the secret.
func (r Result) Denied() bool {
	return r.Status == http.StatusUnauthorized || r.Status == http.StatusForbidden
}

// Do wakes the member once.
func (m Method) Do(ctx context.Context) Result {
	if err := m.Check(); err != nil {
		return Result{Outcome: Unreachable, Detail: err.Error()}
	}
	return m.post(ctx)
}
