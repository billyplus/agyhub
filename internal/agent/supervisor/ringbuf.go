package supervisor

import (
	"sync"
	"time"

	"agyhub/internal/protocol"
)

const defaultRingCapacity = 2000

// RingBuffer stores the most recent log lines with monotonic sequence numbers.
type RingBuffer struct {
	mu       sync.RWMutex
	entries  []protocol.LogEntry
	capacity int
	nextSeq  int64
}

// NewRingBuffer creates a bounded log buffer with the given line capacity.
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = defaultRingCapacity
	}
	return &RingBuffer{
		entries:  make([]protocol.LogEntry, 0, capacity),
		capacity: capacity,
		nextSeq:  1,
	}
}

// Append records a sanitized line and returns the created LogEntry.
func (r *RingBuffer) Append(stream, line string) protocol.LogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry := protocol.LogEntry{
		Seq:       r.nextSeq,
		Timestamp: time.Now().UTC(),
		Stream:    stream,
		Line:      line,
	}
	r.nextSeq++

	if len(r.entries) >= r.capacity {
		copy(r.entries, r.entries[1:])
		r.entries[len(r.entries)-1] = entry
	} else {
		r.entries = append(r.entries, entry)
	}
	return entry
}

// Snapshot returns up to limit most recent log entries (or all if limit <= 0).
func (r *RingBuffer) Snapshot(limit int) []protocol.LogEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	n := len(r.entries)
	if n == 0 {
		return nil
	}
	start := 0
	if limit > 0 && limit < n {
		start = n - limit
	}
	out := make([]protocol.LogEntry, n-start)
	copy(out, r.entries[start:])
	return out
}
