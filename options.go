package streamgo

// Backpressure controls what happens when a subscriber queue is full.
type Backpressure uint8

const (
	// Block makes the dispatcher wait for room in the subscriber queue. This
	// is the default and the only lossless policy.
	Block Backpressure = iota
	// DropNewest discards the incoming event when the queue is full.
	DropNewest
	// DropOldest discards the oldest queued event to make room for the
	// incoming one. Requires a queue capacity of at least one; with an
	// unbuffered queue it behaves like DropNewest.
	DropOldest
	// CancelSubscriber terminates the subscription that cannot keep up with
	// ErrBackpressure.
	CancelSubscriber
)

const (
	defaultSubscriberBuffer = 0
	defaultPauseBuffer      = 1024
	defaultPreListenBuffer  = 1024
)

type controllerConfig struct {
	buffer          int
	backpressure    Backpressure
	maxSubscribers  int
	pauseBuffer     int
	preListenBuffer int

	unhandled func(error)
	onListen  func()
	onPause   func()
	onResume  func()
	onCancel  func()
}

func newControllerConfig(opts ...ControllerOption) controllerConfig {
	cfg := controllerConfig{
		buffer:          defaultSubscriberBuffer,
		backpressure:    Block,
		maxSubscribers:  0,
		pauseBuffer:     defaultPauseBuffer,
		preListenBuffer: defaultPreListenBuffer,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.buffer < 0 {
		cfg.buffer = 0
	}
	if cfg.maxSubscribers < 0 {
		cfg.maxSubscribers = 0
	}
	if cfg.pauseBuffer < 0 {
		cfg.pauseBuffer = -1
	}
	if cfg.preListenBuffer < 0 {
		cfg.preListenBuffer = -1
	}
	if cfg.backpressure > CancelSubscriber {
		cfg.backpressure = Block
	}
	return cfg
}

// ControllerOption configures a StreamController.
type ControllerOption func(*controllerConfig)

// WithBuffer sets the capacity of each subscriber queue. The default is 0
// (unbuffered). Negative values are normalized to 0.
func WithBuffer(n int) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.buffer = n
	}
}

// WithBackpressure selects the policy applied when a subscriber queue is full.
// Unknown values fall back to Block.
func WithBackpressure(policy Backpressure) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.backpressure = policy
	}
}

// WithMaxSubscribers limits the number of concurrent broadcast listeners.
// Zero (the default) means unlimited. Negative values are normalized to 0.
func WithMaxSubscribers(n int) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.maxSubscribers = n
	}
}

// WithPauseBuffer bounds the number of events buffered for a paused
// subscription. The default is 1024. A negative value means unlimited, which
// matches Dart but can consume unbounded memory.
func WithPauseBuffer(n int) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.pauseBuffer = n
	}
}

// WithPreListenBuffer bounds the number of events buffered by a
// single-subscription controller before a listener attaches. The default is
// 1024; a negative value means unlimited.
func WithPreListenBuffer(n int) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.preListenBuffer = n
	}
}

// WithUnhandledErrorHandler installs a callback invoked when an error reaches
// a subscription without an OnError handler.
func WithUnhandledErrorHandler(fn func(error)) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.unhandled = fn
	}
}

// WithOnListen installs a callback invoked when the first listener attaches.
func WithOnListen(fn func()) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.onListen = fn
	}
}

// WithOnPause installs a callback invoked when a subscription is paused.
func WithOnPause(fn func()) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.onPause = fn
	}
}

// WithOnResume installs a callback invoked when a paused subscription resumes.
func WithOnResume(fn func()) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.onResume = fn
	}
}

// WithOnCancel installs a callback invoked when a subscription is canceled.
func WithOnCancel(fn func()) ControllerOption {
	return func(cfg *controllerConfig) {
		cfg.onCancel = fn
	}
}

type listenConfig struct {
	cancelOnError bool
	buffer        int
	hasBuffer     bool
}

func newListenConfig(opts ...ListenOption) listenConfig {
	var cfg listenConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.buffer < 0 {
		cfg.buffer = 0
	}
	return cfg
}

// ListenOption configures a single Listen call.
type ListenOption func(*listenConfig)

// WithCancelOnError cancels the subscription after the first error.
func WithCancelOnError(cancel bool) ListenOption {
	return func(cfg *listenConfig) {
		cfg.cancelOnError = cancel
	}
}

// WithObserverBuffer overrides the controller queue capacity for a single
// subscription. Negative values are normalized to 0.
func WithObserverBuffer(n int) ListenOption {
	return func(cfg *listenConfig) {
		cfg.buffer = n
		cfg.hasBuffer = true
	}
}
