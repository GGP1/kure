package session

import (
	"sync"
	"time"
)

type timeout struct {
	mu       sync.Mutex
	start    time.Time
	timer    *time.Timer
	duration time.Duration
}

// String implements the fmt.Stringer interface,
// it returns the session time remaining rounded in seconds.
func (t *timeout) String() string {
	return "Time left: " + t.remaining().Round(time.Second).String()
}

// getDuration returns the total duration of the timeout.
//
// The fields are accessed from multiple goroutines, always use the
// accessor methods instead of reading them directly.
func (t *timeout) getDuration() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.duration
}

// remaining returns the time left before the timeout expires.
func (t *timeout) remaining() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.duration - time.Since(t.start)
}

// add adds time to the timeout.
func (t *timeout) add(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if d == 0 {
		return
	}

	if t.duration == 0 {
		t.start = time.Now()
	}

	t.timer.Reset(t.duration - time.Since(t.start) + d)
	t.duration += d
}

// set sets the timeout time.
func (t *timeout) set(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.start = time.Now()
	t.duration = d

	if d == 0 {
		t.timer.Stop()
		return
	}

	t.timer.Reset(d)
}
