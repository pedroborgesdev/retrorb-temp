package flaresolverr

import (
	"context"
	"errors"
	"retrorb/api/internal/ports"
	"sync/atomic"
	"testing"
	"time"
)

type controlledBackend struct {
	started chan string
	release chan struct{}
	active  atomic.Int32
	max     atomic.Int32
	closed  atomic.Bool
}

func (b *controlledBackend) Start(context.Context) error { return nil }
func (b *controlledBackend) Solve(ctx context.Context, u string) (ports.BrowserSession, error) {
	n := b.active.Add(1)
	defer b.active.Add(-1)
	for {
		m := b.max.Load()
		if n <= m || b.max.CompareAndSwap(m, n) {
			break
		}
	}
	b.started <- u
	select {
	case <-b.release:
	case <-ctx.Done():
		return ports.BrowserSession{}, ctx.Err()
	}
	return ports.BrowserSession{URL: u}, nil
}
func (b *controlledBackend) Close() error { b.closed.Store(true); return nil }
func waitQueued(t *testing.T, s *Service, n int) {
	t.Helper()
	deadline := time.After(time.Second)
	for len(s.queue) != n {
		select {
		case <-deadline:
			t.Fatalf("queue size = %d, want %d", len(s.queue), n)
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestServiceSolvesAfterManagedProcessIsStopped(t *testing.T) {
	b := &controlledBackend{started: make(chan string, 1), release: make(chan struct{}, 1)}
	s := newService(b, 4, time.Second)
	defer s.Close()
	if err := s.StopManaged(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.release <- struct{}{}
	session, err := s.Solve(context.Background(), "https://example.com/game")
	if err != nil || session.URL != "https://example.com/game" {
		t.Fatalf("solve after stop = %+v, %v", session, err)
	}
}

func TestFIFOAndCancellationNeverOverlapActiveBrowser(t *testing.T) {
	b := &controlledBackend{started: make(chan string, 8), release: make(chan struct{})}
	s := newService(b, 4, time.Minute)
	defer s.Close()
	first, cancel := context.WithCancel(context.Background())
	returned := make(chan error, 1)
	go func() { _, err := s.Solve(first, "first"); returned <- err }()
	if got := <-b.started; got != "first" {
		t.Fatal(got)
	}
	cancel()
	if err := <-returned; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// First caller is gone, but its browser is STILL busy; queue another job.
	second := make(chan error, 1)
	go func() { _, e := s.Solve(context.Background(), "second"); second <- e }()
	waitQueued(t, s, 1)
	skipped, skip := context.WithCancel(context.Background())
	third := make(chan error, 1)
	go func() { _, e := s.Solve(skipped, "canceled-in-queue"); third <- e }()
	waitQueued(t, s, 2)
	skip()
	<-third
	fourth := make(chan error, 1)
	go func() { _, e := s.Solve(context.Background(), "fourth"); fourth <- e }()
	waitQueued(t, s, 3)
	select {
	case u := <-b.started:
		t.Fatalf("overlapping solve %q", u)
	default:
	}
	b.release <- struct{}{}
	if got := <-b.started; got != "second" {
		t.Fatal(got)
	}
	b.release <- struct{}{}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if got := <-b.started; got != "fourth" {
		t.Fatal(got)
	}
	b.release <- struct{}{}
	if err := <-fourth; err != nil {
		t.Fatal(err)
	}
	if b.max.Load() != 1 {
		t.Fatal("concurrency exceeded one", b.max.Load())
	}
}
func TestQueueBackpressureAndShutdown(t *testing.T) {
	b := &controlledBackend{started: make(chan string, 8), release: make(chan struct{})}
	s := newService(b, 1, time.Minute)
	go s.Solve(context.Background(), "busy")
	<-b.started
	waiting := make(chan error, 1)
	go func() { _, e := s.Solve(context.Background(), "waiting"); waiting <- e }()
	waitQueued(t, s, 1)
	if _, err := s.Solve(context.Background(), "overflow"); !errors.Is(err, ErrQueueFull) {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-waiting; !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.Solve(context.Background(), "after-close"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if !b.closed.Load() || b.active.Load() != 0 {
		t.Fatal("shutdown did not drain browser")
	}
}

type recoveringBackend struct {
	controlledBackend
	attempts int
}

func (b *recoveringBackend) CanRetry() bool { return true }
func (b *recoveringBackend) Solve(ctx context.Context, u string) (ports.BrowserSession, error) {
	result, err := b.controlledBackend.Solve(ctx, u)
	b.attempts++
	if b.attempts == 1 {
		return ports.BrowserSession{}, errors.New("terminated failed browser")
	}
	return result, err
}
func TestRecoveryRetainsQueueSlotUntilRetryCompletes(t *testing.T) {
	b := &recoveringBackend{controlledBackend: controlledBackend{started: make(chan string, 8), release: make(chan struct{})}}
	s := newService(b, 4, time.Minute)
	defer s.Close()
	first := make(chan error, 1)
	go func() { _, err := s.Solve(context.Background(), "first"); first <- err }()
	if got := <-b.started; got != "first" {
		t.Fatal(got)
	}
	second := make(chan error, 1)
	go func() { _, err := s.Solve(context.Background(), "second"); second <- err }()
	waitQueued(t, s, 1)
	b.release <- struct{}{}
	if got := <-b.started; got != "first" {
		t.Fatal("retry lost queue slot", got)
	}
	b.release <- struct{}{}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if got := <-b.started; got != "second" {
		t.Fatal(got)
	}
	b.release <- struct{}{}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if b.max.Load() != 1 {
		t.Fatal("overlapping browsers")
	}
}
