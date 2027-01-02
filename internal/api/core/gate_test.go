package core

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewGate_ClampsNonPositiveToOne(t *testing.T) {
	for _, n := range []int{0, -1, -100} {
		g := newGate(n)
		if cap(g.tokens) != 1 {
			t.Errorf("newGate(%d): capacity = %d, want 1", n, cap(g.tokens))
		}
	}
}

func TestNewGate_UsesGivenCapacity(t *testing.T) {
	g := newGate(5)
	if cap(g.tokens) != 5 {
		t.Errorf("capacity = %d, want 5", cap(g.tokens))
	}
}

// TestGate_BoundsConcurrency verifies the gate never admits more than n holders at
// once, even under many goroutines contending for it.
func TestGate_BoundsConcurrency(t *testing.T) {
	const limit = 3
	const goroutines = 50
	g := newGate(limit)

	var inFlight atomic.Int32
	var maxSeen atomic.Int32
	var wg sync.WaitGroup

	for range goroutines {
		wg.Go(func() {
			g.acquire()
			defer g.release()

			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			inFlight.Add(-1)
		})
	}
	wg.Wait()

	if got := maxSeen.Load(); got > limit {
		t.Errorf("max concurrent holders = %d, want <= %d", got, limit)
	}
}

// TestGate_ReleaseAllowsReuse verifies a released slot can be reacquired, i.e. the
// gate is a reusable semaphore rather than a one-shot latch.
func TestGate_ReleaseAllowsReuse(t *testing.T) {
	g := newGate(1)
	done := make(chan struct{})

	g.acquire()
	go func() {
		g.acquire() // blocks until the first holder releases
		g.release()
		close(done)
	}()

	select {
	case <-done:
		t.Fatal("second acquire succeeded before release")
	case <-time.After(20 * time.Millisecond):
		// expected: still blocked
	}

	g.release()

	select {
	case <-done:
		// expected: second acquire now proceeds
	case <-time.After(time.Second):
		t.Fatal("second acquire did not proceed after release")
	}
}
