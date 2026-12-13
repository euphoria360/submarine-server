package logbuf

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestTeeHandlerAndRing(t *testing.T) {
	ring := New(2)
	var out bytes.Buffer
	logger := slog.New(NewTeeHandler(slog.NewTextHandler(&out, nil), ring))

	logger.Info("first", "k", "v1")
	logger.With("comp", "api").Warn("second", "count", 2)
	logger.Error("third", "err", "boom")

	if !strings.Contains(out.String(), "first") || !strings.Contains(out.String(), "third") {
		t.Fatalf("primary handler missing output: %s", out.String())
	}

	entries := ring.Entries()
	if len(entries) != 2 {
		t.Fatalf("len = %d, want 2", len(entries))
	}
	// Newest-first: third, then second.
	if entries[0].Message != "third" || entries[0].Level != slog.LevelError {
		t.Fatalf("entries[0] = %+v, want third/ERROR", entries[0])
	}
	if entries[1].Message != "second" || !strings.Contains(entries[1].Attrs, "comp=api") || !strings.Contains(entries[1].Attrs, "count=2") {
		t.Fatalf("entries[1] = %+v, want second with comp=api count=2", entries[1])
	}

	ring.Clear()
	if len(ring.Entries()) != 0 {
		t.Fatalf("expected empty ring after Clear")
	}
}
