package streamgo

import (
	"context"
	"sync"
	"sync/atomic"
)

// Observer receives the events of a subscription. All callbacks are optional
// and are invoked from the subscription's own goroutine, so they may block
// without stalling other subscriptions.
type Observer[T any] struct {
	OnData  func(T)
	OnError func(error)
	OnDone  func()
}

type subscriptionConfig[T any] struct {
	obs           Observer[T]
	cancelOnError bool
	initial       []Event[T]
	capacity      int
	policy        Backpressure
	pauseLimit    int
	pausePolicy   Backpressure
	unhandled     func(error)
	onPause       func()
	onResume      func()
	teardown      func()
	onFinish      func()
}

// Subscription represents a listener attached to a stream.
//
// Cancel stops the subscription after the current callback returns. Pause and
// Resume implement Dart-style buffering. Subscription methods are safe for
// concurrent use.
type Subscription[T any] struct {
	obs           Observer[T]
	cancelOnError bool
	initial       []Event[T]
	capacity      int
	policy        Backpressure
	pauseLimit    int
	pausePolicy   Backpressure
	unhandled     func(error)
	onPause       func()
	onResume      func()
	teardown      func()
	onFinish      func()

	cancelCh chan struct{}
	finished chan struct{}
	fail     chan error
	wake     chan struct{}
	space    chan struct{}

	canceled   atomic.Bool
	finishOnce sync.Once

	bufMu   sync.Mutex
	queue   []Event[T]
	paused  bool
	closed  bool
	waiting bool

	errMu sync.Mutex
	err   error

	dropped atomic.Uint64
}

func newSubscription[T any](cfg subscriptionConfig[T]) *Subscription[T] {
	return &Subscription[T]{
		obs:           cfg.obs,
		cancelOnError: cfg.cancelOnError,
		initial:       cfg.initial,
		capacity:      cfg.capacity,
		policy:        cfg.policy,
		pauseLimit:    cfg.pauseLimit,
		pausePolicy:   cfg.pausePolicy,
		unhandled:     cfg.unhandled,
		onPause:       cfg.onPause,
		onResume:      cfg.onResume,
		teardown:      cfg.teardown,
		onFinish:      cfg.onFinish,
		cancelCh:      make(chan struct{}),
		finished:      make(chan struct{}),
		fail:          make(chan error, 1),
		wake:          make(chan struct{}, 1),
		space:         make(chan struct{}, 1),
	}
}

func (s *Subscription[T]) start() {
	go s.run()
}

// Done is closed when the subscription is completely finished, including the
// currently running callback.
func (s *Subscription[T]) Done() <-chan struct{} {
	return s.finished
}

// Cancel stops the subscription. It is idempotent and does not wait for the
// currently running callback; use CancelAndWait for that.
func (s *Subscription[T]) Cancel() {
	s.cancel()
}

func (s *Subscription[T]) cancel() {
	if !s.canceled.CompareAndSwap(false, true) {
		return
	}
	// Remove the subscription (and fire OnCancel) before waking the worker,
	// so a concurrent natural completion cannot race us to the map entry.
	if s.teardown != nil {
		s.teardown()
	}
	close(s.cancelCh)
}

// CancelAndWait cancels the subscription and waits until it is finished or the
// context is done.
func (s *Subscription[T]) CancelAndWait(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.Cancel()
	select {
	case <-s.finished:
		return nil
	default:
	}
	select {
	case <-s.finished:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Pause suspends delivery. Incoming events are buffered according to the pause
// buffer configuration. Pause is idempotent.
func (s *Subscription[T]) Pause() {
	s.bufMu.Lock()
	if s.paused {
		s.bufMu.Unlock()
		return
	}
	s.paused = true
	s.bufMu.Unlock()

	signal(s.wake)
	// A dispatcher may be blocked waiting for queue space. Wake it so it can
	// observe the paused state and switch to the pause buffer instead.
	signal(s.space)
	if s.onPause != nil {
		s.onPause()
	}
}

// Resume restarts delivery of buffered events. Resume without a preceding Pause
// is a no-op.
func (s *Subscription[T]) Resume() {
	s.bufMu.Lock()
	if !s.paused {
		s.bufMu.Unlock()
		return
	}
	s.paused = false
	s.bufMu.Unlock()

	signal(s.wake)
	if s.onResume != nil {
		s.onResume()
	}
}

// IsPaused reports whether the subscription is currently paused.
func (s *Subscription[T]) IsPaused() bool {
	s.bufMu.Lock()
	defer s.bufMu.Unlock()
	return s.paused
}

// Err returns the error that terminated the subscription, if any.
func (s *Subscription[T]) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Dropped reports how many events were discarded by a buffer overflow policy.
func (s *Subscription[T]) Dropped() uint64 {
	return s.dropped.Load()
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *Subscription[T]) setErr(err error) {
	s.errMu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.errMu.Unlock()
}

func (s *Subscription[T]) finish() {
	s.finishOnce.Do(func() {
		close(s.finished)
	})
}

func (s *Subscription[T]) run() {
	defer func() {
		if s.onFinish != nil {
			s.onFinish()
		}
		s.finish()
	}()

	if !s.deliverAll(s.initial) {
		return
	}
	s.initial = nil

	for {
		paused := s.isPaused()
		if paused {
			select {
			case <-s.cancelCh:
				s.reportPendingFail()
				return
			case err := <-s.fail:
				s.fatal(err)
				return
			case <-s.wake:
			}
			continue
		}

		if ev, ok, closed := s.next(); ok {
			if !s.deliver(ev) {
				return
			}
			continue
		} else if closed {
			s.done()
			return
		}

		select {
		case <-s.cancelCh:
			s.reportPendingFail()
			return
		case err := <-s.fail:
			s.fatal(err)
			return
		case <-s.wake:
		}
	}
}

func (s *Subscription[T]) isPaused() bool {
	s.bufMu.Lock()
	defer s.bufMu.Unlock()
	return s.paused
}

// push enqueues an event according to the active buffer policy. It returns
// false when the subscription is closed or canceled.
func (s *Subscription[T]) push(ev Event[T]) bool {
	for {
		s.bufMu.Lock()
		if s.closed {
			s.bufMu.Unlock()
			return false
		}
		select {
		case <-s.cancelCh:
			s.bufMu.Unlock()
			return false
		default:
		}

		limit := s.capacity
		policy := s.policy
		if s.paused {
			limit = s.pauseLimit
			policy = s.pausePolicy
		}

		hasRoom := limit < 0 || len(s.queue) < limit
		if limit == 0 && s.waiting && len(s.queue) == 0 {
			hasRoom = true
		}
		if hasRoom {
			s.queue = append(s.queue, ev)
			s.waiting = false
			s.bufMu.Unlock()
			signal(s.wake)
			return true
		}

		switch policy {
		case DropNewest:
			s.dropped.Add(1)
			s.bufMu.Unlock()
			return true
		case DropOldest:
			if limit == 0 && len(s.queue) == 0 {
				// No buffered event to evict on an unbuffered queue.
				s.dropped.Add(1)
				s.bufMu.Unlock()
				return true
			}
			if len(s.queue) > 0 {
				s.queue = s.queue[1:]
				s.dropped.Add(1)
			}
			s.queue = append(s.queue, ev)
			s.bufMu.Unlock()
			signal(s.wake)
			return true
		case CancelSubscriber:
			s.bufMu.Unlock()
			// Let the worker report the error and cancel the subscription, so
			// user callbacks never run on the dispatcher goroutine.
			s.setErr(ErrBackpressure)
			select {
			case s.fail <- ErrBackpressure:
			default:
			}
			return false
		default:
			if s.paused {
				// A paused subscription must never block the whole stream.
				s.dropped.Add(1)
				s.bufMu.Unlock()
				return true
			}
			s.bufMu.Unlock()
			select {
			case <-s.space:
			case <-s.cancelCh:
				return false
			}
		}
	}
}

// next atomically pops the next event or reports that the subscription is
// closed. Keeping the pop and the closed check under the same lock prevents a
// push/close race from losing the last queued event.
func (s *Subscription[T]) next() (Event[T], bool, bool) {
	s.bufMu.Lock()
	defer s.bufMu.Unlock()

	var zero Event[T]
	if s.paused {
		return zero, false, false
	}
	if len(s.queue) > 0 {
		ev := s.queue[0]
		s.queue = s.queue[1:]
		s.waiting = false
		signal(s.space)
		return ev, true, false
	}
	if s.closed {
		return zero, false, true
	}
	if !s.waiting {
		s.waiting = true
		// Wake a producer blocked on an unbuffered queue.
		signal(s.space)
	}
	return zero, false, false
}

// close marks the subscription as ended. The worker drains queued events and
// then calls OnDone (unless paused, in which case Dart semantics delay the done
// event until Resume).
func (s *Subscription[T]) close() {
	s.bufMu.Lock()
	s.closed = true
	s.bufMu.Unlock()
	signal(s.wake)
}

func (s *Subscription[T]) deliverAll(events []Event[T]) bool {
	for _, ev := range events {
		select {
		case <-s.cancelCh:
			return false
		default:
		}
		if !s.deliver(ev) {
			return false
		}
	}
	return true
}

func (s *Subscription[T]) deliver(ev Event[T]) bool {
	if ev.Err != nil {
		s.callError(ev.Err)
		if s.cancelOnError {
			s.setErr(ev.Err)
			s.cancel()
			return false
		}
		return true
	}
	if s.obs.OnData != nil {
		s.obs.OnData(ev.Data)
	}
	return true
}

func (s *Subscription[T]) callError(err error) {
	if s.obs.OnError != nil {
		s.obs.OnError(err)
		return
	}
	if s.unhandled != nil {
		s.unhandled(err)
	}
}

func (s *Subscription[T]) reportPendingFail() {
	select {
	case err := <-s.fail:
		s.setErr(err)
		s.callError(err)
	default:
	}
}

// fatal terminates the subscription with err: it reports the error and removes
// the subscription from its controller.
func (s *Subscription[T]) fatal(err error) {
	s.setErr(err)
	s.callError(err)
	s.cancel()
}

func (s *Subscription[T]) done() {
	if s.obs.OnDone != nil {
		s.obs.OnDone()
	}
}
