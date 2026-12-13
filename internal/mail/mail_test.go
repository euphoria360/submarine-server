package mail

import (
	"io"
	"log/slog"
	"testing"
)

func TestOutboxRingAndCodeExtraction(t *testing.T) {
	ob := NewOutbox(2)
	mailer := LogMailer{
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Outbox: ob,
	}

	_ = mailer.Send("a@example.com", "Verify", "Code:\n\n    0123456789abcdef0123456789abcdef\n")
	_ = mailer.Send("b@example.com", "Reset", "Code:\n\n    fedcba9876543210fedcba9876543210\n")
	_ = mailer.Send("c@example.com", "Notice", "No code in this body")

	got := ob.List()
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	// Newest-first ordering: c@example.com, then b@example.com.
	if got[0].To != "c@example.com" || got[0].Code != "" {
		t.Fatalf("got[0] = %+v, want c@example.com with empty code", got[0])
	}
	if got[1].To != "b@example.com" || got[1].Code != "fedcba9876543210fedcba9876543210" {
		t.Fatalf("got[1] = %+v, want b@example.com with extracted code", got[1])
	}

	ob.Clear()
	if len(ob.List()) != 0 {
		t.Fatalf("expected empty outbox after Clear")
	}
}
