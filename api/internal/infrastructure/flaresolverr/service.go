package flaresolverr

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"retrorb/api/internal/ports"
)

var (
	ErrClosed    = errors.New("flaresolverr is closed")
	ErrQueueFull = errors.New("flaresolverr resolution queue is full; try again later")
)

type backend interface {
	Start(context.Context) error
	Solve(context.Context, string) (ports.BrowserSession, error)
	Close() error
}

type job struct {
	ctx    context.Context
	url    string
	stop   bool
	result chan result
}
type result struct {
	session ports.BrowserSession
	err     error
}

type Service struct {
	backend     backend
	queue       chan job
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	startOnce   sync.Once
	closeOnce   sync.Once
	timeout     time.Duration
	idleTimeout time.Duration
	closeErr    error
}

func New(opts Options) *Service {
	return newServiceWithIdle(newManagedBackend(opts), 64, opts.jobTimeout(), opts.idleTimeout())
}
func newService(b backend, capacity int, timeout time.Duration) *Service {
	return newServiceWithIdle(b, capacity, timeout, 0)
}
func newServiceWithIdle(b backend, capacity int, timeout time.Duration, idleTimeout time.Duration) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		backend:     b,
		queue:       make(chan job, capacity),
		ctx:         ctx,
		cancel:      cancel,
		done:        make(chan struct{}),
		timeout:     timeout,
		idleTimeout: idleTimeout,
	}
}
func (s *Service) startWorker()                    { s.startOnce.Do(func() { go s.run() }) }
func (s *Service) Start(ctx context.Context) error { _, err := s.submit(ctx, ""); return err }
func (s *Service) Solve(ctx context.Context, target string) (ports.BrowserSession, error) {
	if target == "" {
		return ports.BrowserSession{}, errors.New("challenge URL is required")
	}
	return s.submit(ctx, target)
}
func (s *Service) submit(ctx context.Context, target string) (ports.BrowserSession, error) {
	if err := ctx.Err(); err != nil {
		return ports.BrowserSession{}, err
	}
	if s.ctx.Err() != nil {
		return ports.BrowserSession{}, ErrClosed
	}
	s.startWorker()
	j := job{ctx: ctx, url: target, result: make(chan result, 1)}
	select {
	case s.queue <- j:
	default:
		return ports.BrowserSession{}, ErrQueueFull
	}
	select {
	case r := <-j.result:
		return r.session, r.err
	case <-ctx.Done():
		return ports.BrowserSession{}, ctx.Err()
	case <-s.ctx.Done():
		return ports.BrowserSession{}, ErrClosed
	}
}
func (s *Service) run() {
	defer close(s.done)
	defer func() { s.closeErr = s.backend.Close() }()

	active := false
	var idleTimer *time.Timer
	var idleCh <-chan time.Time
	stopIdle := func() {
		if idleTimer != nil {
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer = nil
		}
		idleCh = nil
	}
	armIdle := func() {
		if active && s.idleTimeout > 0 {
			stopIdle()
			idleTimer = time.NewTimer(s.idleTimeout)
			idleCh = idleTimer.C
		}
	}
	defer stopIdle()

	for {
		select {
		case <-s.ctx.Done():
			return
		default:
		}
		select {
		case <-s.ctx.Done():
			return
		case <-idleCh:
			idleTimer = nil
			idleCh = nil
			if active {
				_ = s.backend.Close()
				active = false
			}
		case j := <-s.queue:
			stopIdle()
			if j.stop {
				j.result <- result{err: s.backend.Close()}
				active = false
				continue
			}
			if err := j.ctx.Err(); err != nil {
				j.result <- result{err: err}
				armIdle()
				continue
			}

			ctx, cancel := context.WithTimeout(s.ctx, s.timeout)
			var r result
			for attempt := 0; attempt < 2; attempt++ {
				if err := s.backend.Start(ctx); err != nil {
					r.err = err
				} else {
					active = true
					if j.url != "" {
						r.session, r.err = s.backend.Solve(ctx, j.url)
					} else {
						r.err = nil
					}
				}
				recovery, ok := s.backend.(interface{ CanRetry() bool })
				if r.err == nil || j.ctx.Err() != nil || ctx.Err() != nil || !ok || !recovery.CanRetry() {
					break
				}
			}
			cancel()
			if r.err != nil {
				r.err = fmt.Errorf("flaresolverr: %w", r.err)
			}
			j.result <- r
			armIdle()
		}
	}
}

func (s *Service) StopManaged(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return ErrClosed
	}
	s.startWorker()
	j := job{ctx: ctx, stop: true, result: make(chan result, 1)}
	select {
	case s.queue <- j:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return ErrClosed
	}
	select {
	case r := <-j.result:
		return r.err
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return ErrClosed
	}
}
func (s *Service) Close() error {
	s.closeOnce.Do(func() { s.cancel(); s.startWorker(); <-s.done })
	return s.closeErr
}
