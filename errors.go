package streamgo

import "errors"

// Sentinel errors returned by the package. Use errors.Is to test them.
var (
	// ErrClosed is returned when adding to a controller that has been closed.
	ErrClosed = errors.New("streamgo: controller closed")
	// ErrAlreadyListened is returned when a single-subscription stream is
	// listened to more than once.
	ErrAlreadyListened = errors.New("streamgo: stream already has a listener")
	// ErrTooManySubscribers is returned when the configured subscriber limit
	// has been reached.
	ErrTooManySubscribers = errors.New("streamgo: too many subscribers")
	// ErrNilError is returned by AddError when the supplied error is nil.
	ErrNilError = errors.New("streamgo: nil error")
	// ErrBackpressure is returned (or delivered) when a subscriber queue is
	// full and the configured policy does not allow waiting.
	ErrBackpressure = errors.New("streamgo: subscriber queue full")
	// ErrCanceled is reported by subscriptions that are canceled by the user.
	ErrCanceled = errors.New("streamgo: subscription canceled")
)
