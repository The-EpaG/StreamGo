package streamgo

// Event is one element of a stream: either data or an error.
//
// Exactly one of the fields is meaningful for a given event. Data events have
// Err == nil; error events always have a non-nil Err.
type Event[T any] struct {
	Data T
	Err  error
}

func dataEvent[T any](value T) Event[T] {
	return Event[T]{Data: value}
}

func errorEvent[T any](err error) Event[T] {
	return Event[T]{Err: err}
}
