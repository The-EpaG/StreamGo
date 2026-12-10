package streamgo

import (
	"context"
	"sync"
)

type state uint8

const (
	stateOpen state = iota
	stateClosing
	stateClosed
)

// StreamController is the producer side of a stream. It is safe for concurrent
// use by multiple producers.
type StreamController[T any] struct {
	mu           sync.Mutex
	st           state
	broadcast    bool
	opts         controllerConfig
	stream       *Stream[T]
	subs         map[*Subscription[T]]struct{}
	pending      []Event[T]
	everListened bool
	started      bool

	input   chan Event[T]
	closing chan struct{}
	done    chan struct{}

	sendMu    sync.RWMutex
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// NewStreamController creates a single-subscription controller, mirroring
// Dart's default StreamController.
func NewStreamController[T any](opts ...ControllerOption) *StreamController[T] {
	return newController[T](false, opts...)
}

// NewBroadcastController creates a controller that delivers every event to all
// active listeners.
func NewBroadcastController[T any](opts ...ControllerOption) *StreamController[T] {
	return newController[T](true, opts...)
}

func newController[T any](broadcast bool, opts ...ControllerOption) *StreamController[T] {
	c := &StreamController[T]{
		st:        stateOpen,
		broadcast: broadcast,
		opts:      newControllerConfig(opts...),
		subs:      make(map[*Subscription[T]]struct{}),
		input:     make(chan Event[T]),
		closing:   make(chan struct{}),
		done:      make(chan struct{}),
	}
	c.stream = &Stream[T]{c: c}
	return c
}

// ensureStartedLocked starts the dispatcher and the finalizer on first use.
// c.mu must be held. Controllers are lazy so that unlistened transformed
// streams do not keep any goroutine alive.
func (c *StreamController[T]) ensureStartedLocked() {
	if c.started {
		return
	}
	c.started = true
	c.wg.Add(1) // dispatcher
	go c.run()
	go c.finalize()
}

// Stream returns the stream owned by the controller. The same pointer is
// returned on every call.
func (c *StreamController[T]) Stream() *Stream[T] {
	return c.stream
}

// Add sends a data event to the stream.
//
// It returns [ErrClosed] if the controller has been closed, [ErrBackpressure]
// if the single-subscription pre-listen buffer is full, or the context error
// when using AddContext.
func (c *StreamController[T]) Add(value T) error {
	return c.add(context.Background(), dataEvent(value))
}

// AddContext is like Add but also stops waiting when ctx is done.
func (c *StreamController[T]) AddContext(ctx context.Context, value T) error {
	return c.add(normalizeContext(ctx), dataEvent(value))
}

// AddError sends an error event to the stream.
func (c *StreamController[T]) AddError(err error) error {
	if err == nil {
		return ErrNilError
	}
	return c.add(context.Background(), errorEvent[T](err))
}

// AddErrorContext is like AddError but also stops waiting when ctx is done.
func (c *StreamController[T]) AddErrorContext(ctx context.Context, err error) error {
	if err == nil {
		return ErrNilError
	}
	return c.add(normalizeContext(ctx), errorEvent[T](err))
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (c *StreamController[T]) add(ctx context.Context, ev Event[T]) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	c.sendMu.RLock()
	defer c.sendMu.RUnlock()

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	c.mu.Lock()
	if c.st != stateOpen {
		c.mu.Unlock()
		return ErrClosed
	}
	c.ensureStartedLocked()
	if !c.broadcast && !c.everListened {
		limit := c.opts.preListenBuffer
		if limit >= 0 && len(c.pending) >= limit {
			c.mu.Unlock()
			return ErrBackpressure
		}
		c.pending = append(c.pending, ev)
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()

	select {
	case c.input <- ev:
		return nil
	case <-c.closing:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops accepting events. It is idempotent and non-blocking: queued
// events and callbacks may still be running when it returns. Use Wait to wait
// for completion.
func (c *StreamController[T]) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		if c.st != stateOpen {
			c.mu.Unlock()
			return
		}
		if !c.started {
			// Nothing was ever added or listened to: there is no dispatcher
			// and no finalizer to wait for.
			c.st = stateClosed
			close(c.closing)
			close(c.done)
			c.mu.Unlock()
			return
		}
		c.st = stateClosing
		close(c.closing)
		c.mu.Unlock()

		// Wait for producers that are already inside add, then close the input
		// channel. No sender can reach the channel after this point.
		c.sendMu.Lock()
		//lint:ignore SA2001 intentional barrier: wait for in-flight senders
		c.sendMu.Unlock() //nolint:staticcheck // intentional barrier: wait for in-flight senders
		close(c.input)
	})
	return nil
}

// Done is closed when the controller and all its subscriptions are finished.
func (c *StreamController[T]) Done() <-chan struct{} {
	return c.done
}

// Wait waits until the controller is completely finished or ctx is done.
func (c *StreamController[T]) Wait(ctx context.Context) error {
	ctx = normalizeContext(ctx)
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// IsClosed reports whether the controller no longer accepts events.
func (c *StreamController[T]) IsClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st != stateOpen
}

// HasListener reports whether at least one subscription is currently active.
func (c *StreamController[T]) HasListener() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.subs) > 0
}

func (c *StreamController[T]) run() {
	defer c.wg.Done()

	for ev := range c.input {
		c.dispatch(ev)
	}

	c.mu.Lock()
	subs := make([]*Subscription[T], 0, len(c.subs))
	for sub := range c.subs {
		subs = append(subs, sub)
	}
	c.mu.Unlock()

	for _, sub := range subs {
		sub.close()
	}
}

func (c *StreamController[T]) dispatch(ev Event[T]) {
	c.mu.Lock()
	if len(c.subs) == 0 {
		c.mu.Unlock()
		return
	}
	subs := make([]*Subscription[T], 0, len(c.subs))
	for sub := range c.subs {
		subs = append(subs, sub)
	}
	c.mu.Unlock()

	for _, sub := range subs {
		sub.push(ev)
	}
}

func (c *StreamController[T]) finalize() {
	c.wg.Wait()
	c.mu.Lock()
	c.st = stateClosed
	c.mu.Unlock()
	close(c.done)
}

func (c *StreamController[T]) listen(obs Observer[T], cfg listenConfig) (*Subscription[T], error) {
	capacity := c.opts.buffer
	if cfg.hasBuffer {
		capacity = cfg.buffer
	}

	c.mu.Lock()
	if c.broadcast && c.opts.maxSubscribers > 0 && len(c.subs) >= c.opts.maxSubscribers {
		c.mu.Unlock()
		return nil, ErrTooManySubscribers
	}

	closed := c.st != stateOpen
	first := false
	var initial []Event[T]

	if !closed {
		c.ensureStartedLocked()
	}
	if c.broadcast {
		first = !closed && len(c.subs) == 0
	} else {
		initial = c.pending
		c.pending = nil
		first = true
		c.everListened = true
		if !closed {
			c.wg.Add(1)
		}
	}
	if c.broadcast && !closed {
		c.wg.Add(1)
	}

	var sub *Subscription[T]
	sub = newSubscription(subscriptionConfig[T]{
		obs:           obs,
		cancelOnError: cfg.cancelOnError,
		initial:       initial,
		capacity:      capacity,
		policy:        c.opts.backpressure,
		pauseLimit:    c.opts.pauseBuffer,
		pausePolicy:   c.opts.backpressure,
		unhandled:     c.opts.unhandled,
		onPause:       c.opts.onPause,
		onResume:      c.opts.onResume,
		teardown:      func() { c.removeSubscriber(sub) },
		onFinish:      func() { c.forgetSubscriber(sub) },
	})

	if !closed {
		c.subs[sub] = struct{}{}
	}
	c.mu.Unlock()

	if closed {
		sub.close()
		sub.start()
	} else {
		go func() {
			defer c.wg.Done()
			sub.run()
		}()
	}

	if first && c.opts.onListen != nil {
		c.opts.onListen()
	}
	return sub, nil
}

func (c *StreamController[T]) removeSubscriber(sub *Subscription[T]) {
	c.mu.Lock()
	_, ok := c.subs[sub]
	if ok {
		delete(c.subs, sub)
	}
	c.mu.Unlock()
	if ok && c.opts.onCancel != nil {
		c.opts.onCancel()
	}
}

func (c *StreamController[T]) forgetSubscriber(sub *Subscription[T]) {
	c.mu.Lock()
	delete(c.subs, sub)
	c.mu.Unlock()
}
