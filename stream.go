package streamgo

import "sync"

// Stream is a sequence of asynchronous events of type T.
//
// A Stream is obtained from a [StreamController]. A single-subscription stream
// can be listened to only once; a broadcast stream can have many listeners.
type Stream[T any] struct {
	c        *StreamController[T]
	mu       sync.Mutex
	listened bool
	onListen func()
}

// Listen attaches an observer to the stream.
//
// For a single-subscription stream, the first call succeeds and every
// subsequent call returns [ErrAlreadyListened], even after cancellation.
func (s *Stream[T]) Listen(obs Observer[T], opts ...ListenOption) (*Subscription[T], error) {
	cfg := newListenConfig(opts...)
	return s.listen(obs, cfg)
}

// ListenFuncs is a convenience wrapper around Listen for data/error callbacks.
func (s *Stream[T]) ListenFuncs(onData func(T), onError func(error), opts ...ListenOption) (*Subscription[T], error) {
	return s.Listen(Observer[T]{OnData: onData, OnError: onError}, opts...)
}

func (s *Stream[T]) listen(obs Observer[T], cfg listenConfig) (*Subscription[T], error) {
	c := s.c
	if !c.broadcast {
		s.mu.Lock()
		if s.listened {
			s.mu.Unlock()
			return nil, ErrAlreadyListened
		}
		s.listened = true
		s.mu.Unlock()
	}
	sub, err := c.listen(obs, cfg)
	if err != nil {
		return nil, err
	}
	if s.onListen != nil {
		s.onListen()
	}
	return sub, nil
}
