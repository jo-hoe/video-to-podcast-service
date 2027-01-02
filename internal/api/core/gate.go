package core

// gate is a counting semaphore that bounds how many goroutines may run a section
// of work concurrently. A single gate is shared across all submissions so the
// limit is service-wide rather than per-request: every download (or processing)
// goroutine, regardless of which addItems call spawned it, acquires the same gate.
//
// The zero value is not usable; construct one with newGate.
type gate struct {
	tokens chan struct{}
}

// newGate returns a gate that admits at most n concurrent holders. n is clamped
// to a minimum of 1 so a misconfigured (<=0) limit never deadlocks by admitting
// nobody.
func newGate(n int) *gate {
	if n <= 0 {
		n = 1
	}
	return &gate{tokens: make(chan struct{}, n)}
}

// acquire blocks until a slot is free, then takes it. Each acquire must be paired
// with exactly one release, idiomatically via `defer g.release()`.
func (g *gate) acquire() {
	g.tokens <- struct{}{}
}

// release returns a previously acquired slot.
func (g *gate) release() {
	<-g.tokens
}
