package streamgo

import (
	"context"
	"iter"
	"sync"
)

// All returns an iterator over the stream events. Data values are yielded with
// a nil error; stream errors are yielded as the second value.
//
// Breaking out of the loop cancels the subscription. For a single-subscription
// stream, All consumes the only available subscription.
func (s *Stream[T]) All() iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		ch := make(chan Event[T])
		stop := make(chan struct{})

		var closeOnce sync.Once
		sub, err := s.Listen(Observer[T]{
			OnData: func(value T) {
				select {
				case ch <- dataEvent(value):
				case <-stop:
				}
			},
			OnError: func(err error) {
				select {
				case ch <- errorEvent[T](err):
				case <-stop:
				}
			},
			OnDone: func() {
				closeOnce.Do(func() { close(ch) })
			},
		})
		if err != nil {
			var zero T
			yield(zero, err)
			return
		}

		defer func() {
			close(stop)
			sub.Cancel()
		}()

		for ev := range ch {
			if ev.Err != nil {
				if !yield(ev.Data, ev.Err) {
					return
				}
				continue
			}
			if !yield(ev.Data, nil) {
				return
			}
		}
	}
}

// ForEach calls fn for every data event until the stream ends, fn returns an
// error, or ctx is done. Stream errors are returned after the loop.
func (s *Stream[T]) ForEach(ctx context.Context, fn func(T) error) error {
	ctx = normalizeContext(ctx)

	var (
		fnErr     error
		streamErr error
		cancelReq = make(chan struct{}, 1)
		cancelOne sync.Once
	)

	var sub *Subscription[T]
	sub, err := s.Listen(Observer[T]{
		OnData: func(value T) {
			if err := fn(value); err != nil {
				if fnErr == nil {
					fnErr = err
				}
				cancelOne.Do(func() { cancelReq <- struct{}{} })
			}
		},
		OnError: func(err error) {
			if streamErr == nil {
				streamErr = err
			}
		},
	})
	if err != nil {
		return err
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			sub.Cancel()
		case <-cancelReq:
			sub.Cancel()
		case <-done:
		}
	}()
	defer close(done)

	<-sub.Done()

	if fnErr != nil {
		return fnErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if streamErr != nil {
		return streamErr
	}
	return sub.Err()
}
