package streamgo

import "sync"

// Map returns a stream that applies fn to every data event of s.
//
// The returned stream has the same broadcast/single-subscription nature as s.
// It starts listening to s only when the first listener attaches, and it is
// closed when s ends or when its last listener is canceled.
func Map[T, U any](s *Stream[T], fn func(T) U) *Stream[U] {
	if s == nil {
		panic("streamgo: Map called with a nil stream")
	}
	if fn == nil {
		panic("streamgo: Map requires a non-nil function")
	}
	return pipe(s, mapAdapter[T, U]{fn: fn})
}

// Where returns a stream with the data events of s for which pred is true.
//
// Errors and the end of s are forwarded unchanged.
func Where[T any](s *Stream[T], pred func(T) bool) *Stream[T] {
	if s == nil {
		panic("streamgo: Where called with a nil stream")
	}
	if pred == nil {
		panic("streamgo: Where requires a non-nil predicate")
	}
	return pipe(s, whereAdapter[T]{pred: pred})
}

// Take returns a stream with at most the first n data events of s.
//
// Errors encountered before the limit are forwarded. When the limit is
// reached, the returned stream ends and s is unsubscribed. A non-positive n
// produces an already-closed stream.
func Take[T any](s *Stream[T], n int) *Stream[T] {
	if s == nil {
		panic("streamgo: Take called with a nil stream")
	}
	if n <= 0 {
		c := newDerivedController[T](metaOf(s), nil)
		_ = c.Close()
		return c.Stream()
	}
	return pipe(s, &takeAdapter[T]{remaining: n})
}

// Distinct returns a stream that skips consecutive duplicate data events.
//
// It requires T to be comparable. Use DistinctFunc for custom equality.
func Distinct[T comparable](s *Stream[T]) *Stream[T] {
	return DistinctFunc(s, func(a, b T) bool { return a == b })
}

// DistinctFunc returns a stream that skips consecutive data events for which
// equals returns true. Errors are forwarded and do not reset the last value.
//
// equals must not be nil.
func DistinctFunc[T any](s *Stream[T], equals func(a, b T) bool) *Stream[T] {
	if s == nil {
		panic("streamgo: DistinctFunc called with a nil stream")
	}
	if equals == nil {
		panic("streamgo: DistinctFunc requires a non-nil equality function")
	}
	return pipe(s, &distinctAdapter[T]{equals: equals})
}

// transformAdapter turns one source event into zero or one output events.
// done reports that the transformation is complete and the source can be
// unsubscribed.
type transformAdapter[T, U any] interface {
	apply(value T) (out U, emit bool, done bool)
}

type mapAdapter[T, U any] struct {
	fn func(T) U
}

func (a mapAdapter[T, U]) apply(value T) (U, bool, bool) {
	return a.fn(value), true, false
}

type whereAdapter[T any] struct {
	pred func(T) bool
}

func (a whereAdapter[T]) apply(value T) (T, bool, bool) {
	return value, a.pred(value), false
}

type takeAdapter[T any] struct {
	remaining int
}

func (a *takeAdapter[T]) apply(value T) (T, bool, bool) {
	if a.remaining <= 0 {
		var zero T
		return zero, false, true
	}
	a.remaining--
	return value, true, a.remaining == 0
}

type distinctAdapter[T any] struct {
	equals func(a, b T) bool
	has    bool
	last   T
}

func (a *distinctAdapter[T]) apply(value T) (T, bool, bool) {
	if a.has && a.equals(a.last, value) {
		var zero T
		return zero, false, false
	}
	a.has = true
	a.last = value
	return value, true, false
}

type pipeState[T, U any] struct {
	src     *Stream[T]
	dst     *StreamController[U]
	adapter transformAdapter[T, U]

	mu      sync.Mutex
	sub     *Subscription[T]
	running bool
	done    bool
}

func pipe[T, U any](src *Stream[T], adapter transformAdapter[T, U]) *Stream[U] {
	var p *pipeState[T, U]
	dst := newDerivedController[U](metaOf(src), func() {
		if p != nil {
			p.onDerivedCancel()
		}
	})
	p = &pipeState[T, U]{src: src, dst: dst, adapter: adapter}

	stream := dst.Stream()
	stream.onListen = p.start
	return stream
}

type streamMeta struct {
	broadcast       bool
	buffer          int
	backpressure    Backpressure
	pauseBuffer     int
	preListenBuffer int
}

func metaOf[T any](s *Stream[T]) streamMeta {
	return streamMeta{
		broadcast:       s.c.broadcast,
		buffer:          s.c.opts.buffer,
		backpressure:    s.c.opts.backpressure,
		pauseBuffer:     s.c.opts.pauseBuffer,
		preListenBuffer: s.c.opts.preListenBuffer,
	}
}

func newDerivedController[U any](meta streamMeta, onCancel func()) *StreamController[U] {
	opts := []ControllerOption{
		WithBuffer(meta.buffer),
		WithBackpressure(meta.backpressure),
		WithPauseBuffer(meta.pauseBuffer),
		WithPreListenBuffer(meta.preListenBuffer),
	}
	if onCancel != nil {
		opts = append(opts, WithOnCancel(onCancel))
	}
	if meta.broadcast {
		return NewBroadcastController[U](opts...)
	}
	return NewStreamController[U](opts...)
}

func (p *pipeState[T, U]) start() {
	p.mu.Lock()
	if p.running || p.done {
		p.mu.Unlock()
		return
	}
	p.running = true
	p.mu.Unlock()

	sub, err := p.src.Listen(Observer[T]{
		OnData:  p.forward,
		OnError: p.forwardError,
		OnDone:  p.finish,
	})
	if err != nil {
		p.fail(err)
		return
	}

	p.mu.Lock()
	p.sub = sub
	done := p.done
	p.mu.Unlock()
	if done {
		sub.Cancel()
	}
}

func (p *pipeState[T, U]) forward(value T) {
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return
	}
	out, emit, done := p.adapter.apply(value)
	p.mu.Unlock()

	if emit {
		_ = p.dst.Add(out)
	}
	if done {
		p.finish()
	}
}

func (p *pipeState[T, U]) forwardError(err error) {
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	if done {
		return
	}
	_ = p.dst.AddError(err)
}

// finish closes the derived stream because the source ended or a Take limit
// was reached.
func (p *pipeState[T, U]) finish() {
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return
	}
	p.done = true
	sub := p.sub
	p.sub = nil
	p.running = false
	p.mu.Unlock()

	_ = p.dst.Close()
	if sub != nil {
		sub.Cancel()
	}
}

// fail terminates the derived stream because the source could not be listened
// to (for example a single-subscription source that was already consumed).
func (p *pipeState[T, U]) fail(err error) {
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return
	}
	p.done = true
	p.running = false
	p.sub = nil
	p.mu.Unlock()

	_ = p.dst.AddError(err)
	_ = p.dst.Close()
}

// onDerivedCancel stops the pump and closes the derived stream when its last
// listener goes away. A transformed stream is single-use: create a new
// transformation to listen again.
func (p *pipeState[T, U]) onDerivedCancel() {
	p.mu.Lock()
	if p.done || p.dst.HasListener() {
		p.mu.Unlock()
		return
	}
	p.done = true
	sub := p.sub
	p.sub = nil
	p.running = false
	p.mu.Unlock()

	if sub != nil {
		sub.Cancel()
	}
	_ = p.dst.Close()
}
