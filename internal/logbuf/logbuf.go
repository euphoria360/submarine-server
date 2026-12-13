// Package logbuf provides a thread-safe in-memory ring buffer and slog.Handler
// tee so recent server logs can be inspected in the admin web UI.
package logbuf

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Entry is a single captured slog record.
type Entry struct {
	Time    time.Time
	Level   slog.Level
	Message string
	Attrs   string
}

// Ring is a bounded, thread-safe in-memory buffer of recent log entries.
type Ring struct {
	mu      sync.Mutex
	cap     int
	entries []Entry
}

// New creates a Ring retaining up to capacity recent log entries.
func New(capacity int) *Ring {
	if capacity <= 0 {
		capacity = 200
	}
	return &Ring{cap: capacity}
}

// Add appends an Entry to the ring buffer.
func (r *Ring) Add(e Entry) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	if len(r.entries) > r.cap {
		r.entries = append([]Entry(nil), r.entries[len(r.entries)-r.cap:]...)
	}
}

// Entries returns captured log entries ordered newest-first.
func (r *Ring) Entries() []Entry {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Entry, len(r.entries))
	for i, e := range r.entries {
		out[len(r.entries)-1-i] = e
	}
	return out
}

// Clear removes all buffered log entries.
func (r *Ring) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = nil
}

// TeeHandler forwards every slog record to Primary and also records a formatted
// Entry into Ring.
type TeeHandler struct {
	Primary slog.Handler
	Ring    *Ring
	prefix  string
	attrs   []slog.Attr
}

func NewTeeHandler(primary slog.Handler, ring *Ring) *TeeHandler {
	return &TeeHandler{Primary: primary, Ring: ring}
}

func (h *TeeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.Primary != nil {
		return h.Primary.Enabled(ctx, level)
	}
	return true
}

func (h *TeeHandler) Handle(ctx context.Context, r slog.Record) error {
	var err error
	if h.Primary != nil {
		err = h.Primary.Handle(ctx, r)
	}
	if h.Ring != nil {
		var parts []string
		for _, a := range h.attrs {
			parts = appendAttr(parts, h.prefix, a)
		}
		r.Attrs(func(a slog.Attr) bool {
			parts = appendAttr(parts, h.prefix, a)
			return true
		})
		t := r.Time
		if t.IsZero() {
			t = time.Now()
		}
		h.Ring.Add(Entry{
			Time:    t.UTC(),
			Level:   r.Level,
			Message: r.Message,
			Attrs:   strings.Join(parts, " "),
		})
	}
	return err
}

func (h *TeeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var p slog.Handler
	if h.Primary != nil {
		p = h.Primary.WithAttrs(attrs)
	}
	combined := make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(combined, h.attrs)
	combined = append(combined, attrs...)
	return &TeeHandler{
		Primary: p,
		Ring:    h.Ring,
		prefix:  h.prefix,
		attrs:   combined,
	}
}

func (h *TeeHandler) WithGroup(name string) slog.Handler {
	var p slog.Handler
	if h.Primary != nil {
		p = h.Primary.WithGroup(name)
	}
	prefix := name
	if h.prefix != "" && name != "" {
		prefix = h.prefix + "." + name
	} else if name == "" {
		prefix = h.prefix
	}
	return &TeeHandler{
		Primary: p,
		Ring:    h.Ring,
		prefix:  prefix,
		attrs:   h.attrs,
	}
}

func appendAttr(dst []string, prefix string, a slog.Attr) []string {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return dst
	}
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	if a.Value.Kind() == slog.KindGroup {
		for _, ga := range a.Value.Group() {
			dst = appendAttr(dst, key, ga)
		}
		return dst
	}
	return append(dst, fmt.Sprintf("%s=%v", key, a.Value))
}
