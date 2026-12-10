package streamgo

import "testing"

func TestOptions_Defaults(t *testing.T) {
	cfg := newControllerConfig()

	if cfg.buffer != 0 {
		t.Fatalf("default buffer = %d, want 0", cfg.buffer)
	}
	if cfg.backpressure != Block {
		t.Fatalf("default backpressure = %v, want Block", cfg.backpressure)
	}
	if cfg.maxSubscribers != 0 {
		t.Fatalf("default maxSubscribers = %d, want 0 (unlimited)", cfg.maxSubscribers)
	}
	if cfg.pauseBuffer != 1024 {
		t.Fatalf("default pauseBuffer = %d, want 1024", cfg.pauseBuffer)
	}
	if cfg.preListenBuffer != 1024 {
		t.Fatalf("default preListenBuffer = %d, want 1024", cfg.preListenBuffer)
	}
}

func TestOptions_Buffer(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   int
		want int
	}{
		{name: "zero", in: 0, want: 0},
		{name: "one", in: 1, want: 1},
		{name: "seven", in: 7, want: 7},
		{name: "negative normalized", in: -3, want: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newControllerConfig(WithBuffer(tt.in))
			if cfg.buffer != tt.want {
				t.Fatalf("buffer = %d, want %d", cfg.buffer, tt.want)
			}
		})
	}
}

func TestOptions_MaxSubscribers(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   int
		want int
	}{
		{name: "zero unlimited", in: 0, want: 0},
		{name: "positive", in: 5, want: 5},
		{name: "negative normalized", in: -2, want: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newControllerConfig(WithMaxSubscribers(tt.in))
			if cfg.maxSubscribers != tt.want {
				t.Fatalf("maxSubscribers = %d, want %d", cfg.maxSubscribers, tt.want)
			}
		})
	}
}

func TestOptions_Backpressure(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   Backpressure
		want Backpressure
	}{
		{name: "block", in: Block, want: Block},
		{name: "drop newest", in: DropNewest, want: DropNewest},
		{name: "drop oldest", in: DropOldest, want: DropOldest},
		{name: "cancel subscriber", in: CancelSubscriber, want: CancelSubscriber},
		{name: "unknown falls back to block", in: 99, want: Block},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newControllerConfig(WithBackpressure(tt.in))
			if cfg.backpressure != tt.want {
				t.Fatalf("backpressure = %v, want %v", cfg.backpressure, tt.want)
			}
		})
	}
}

func TestOptions_PauseAndPreListenBuffers(t *testing.T) {
	for _, tt := range []struct {
		name  string
		opt   ControllerOption
		field func(controllerConfig) int
		want  int
	}{
		{name: "pause zero", opt: WithPauseBuffer(0), field: func(c controllerConfig) int { return c.pauseBuffer }, want: 0},
		{name: "pause positive", opt: WithPauseBuffer(8), field: func(c controllerConfig) int { return c.pauseBuffer }, want: 8},
		{name: "pause negative unlimited", opt: WithPauseBuffer(-1), field: func(c controllerConfig) int { return c.pauseBuffer }, want: -1},
		{name: "prelisten zero", opt: WithPreListenBuffer(0), field: func(c controllerConfig) int { return c.preListenBuffer }, want: 0},
		{name: "prelisten positive", opt: WithPreListenBuffer(8), field: func(c controllerConfig) int { return c.preListenBuffer }, want: 8},
		{name: "prelisten negative unlimited", opt: WithPreListenBuffer(-1), field: func(c controllerConfig) int { return c.preListenBuffer }, want: -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newControllerConfig(tt.opt)
			if got := tt.field(cfg); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestOptions_NilOptionIgnored(t *testing.T) {
	cfg := newControllerConfig(nil)
	if cfg.buffer != 0 || cfg.pauseBuffer != 1024 {
		t.Fatalf("nil option changed defaults: %+v", cfg)
	}
}

func TestListenOptions(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		cfg := newListenConfig()
		if cfg.cancelOnError {
			t.Fatal("cancelOnError should default to false")
		}
		if cfg.hasBuffer {
			t.Fatal("buffer should not be set by default")
		}
	})

	t.Run("cancel on error", func(t *testing.T) {
		cfg := newListenConfig(WithCancelOnError(true))
		if !cfg.cancelOnError {
			t.Fatal("cancelOnError should be true")
		}
	})

	t.Run("observer buffer", func(t *testing.T) {
		cfg := newListenConfig(WithObserverBuffer(4))
		if !cfg.hasBuffer || cfg.buffer != 4 {
			t.Fatalf("buffer = %d, set = %v; want 4, true", cfg.buffer, cfg.hasBuffer)
		}
	})

	t.Run("observer buffer negative", func(t *testing.T) {
		cfg := newListenConfig(WithObserverBuffer(-4))
		if !cfg.hasBuffer || cfg.buffer != 0 {
			t.Fatalf("buffer = %d, set = %v; want 0, true", cfg.buffer, cfg.hasBuffer)
		}
	})
}
