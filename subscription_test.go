package streamgo

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type subHarness[T any] struct {
	sub *Subscription[T]

	dataCh   chan T
	errCh    chan error
	doneCh   chan struct{}
	doneOnce sync.Once
	onDone   atomic.Int32
	canceled atomic.Int32
	onPause  atomic.Int32
	onResume atomic.Int32
}

func newSubHarness[T any](t *testing.T, configure func(*subscriptionConfig[T])) *subHarness[T] {
	t.Helper()

	h := &subHarness[T]{
		dataCh: make(chan T, 256),
		errCh:  make(chan error, 16),
		doneCh: make(chan struct{}),
	}

	cfg := subscriptionConfig[T]{
		capacity:   64,
		policy:     Block,
		pauseLimit: 1024,
		obs: Observer[T]{
			OnData:  func(v T) { h.dataCh <- v },
			OnError: func(err error) { h.errCh <- err },
			OnDone: func() {
				h.onDone.Add(1)
				h.doneOnce.Do(func() { close(h.doneCh) })
			},
		},
		teardown: func() { h.canceled.Add(1) },
		onPause:  func() { h.onPause.Add(1) },
		onResume: func() { h.onResume.Add(1) },
	}
	if configure != nil {
		configure(&cfg)
	}

	h.sub = newSubscription(cfg)
	h.sub.start()
	t.Cleanup(func() {
		h.sub.Cancel()
		waitSubDone(t, h.sub)
	})
	return h
}

func (h *subHarness[T]) send(ev Event[T]) bool {
	return h.sub.push(ev)
}

func (h *subHarness[T]) closeStream() {
	h.sub.close()
}

func waitSubDone[T any](t *testing.T, sub *Subscription[T]) {
	t.Helper()
	select {
	case <-sub.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for subscription to finish")
	}
}

func expectData[T comparable](t *testing.T, h *subHarness[T], want T) {
	t.Helper()
	select {
	case got := <-h.dataCh:
		if got != want {
			t.Fatalf("data = %v, want %v", got, want)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for data %v", want)
	}
}

func expectNoData[T any](t *testing.T, h *subHarness[T]) {
	t.Helper()
	select {
	case got := <-h.dataCh:
		t.Fatalf("unexpected data %v", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestSubscription_DeliversDataAndError(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.send(dataEvent(7))
	expectData(t, h, 7)

	wantErr := errors.New("boom")
	h.send(errorEvent[int](wantErr))

	select {
	case got := <-h.errCh:
		if !errors.Is(got, wantErr) {
			t.Fatalf("error = %v, want %v", got, wantErr)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for error")
	}
}

func TestSubscription_NilCallbacks(t *testing.T) {
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.obs = Observer[int]{}
		cfg.unhandled = func(error) {}
	})

	h.send(dataEvent(1))
	h.send(errorEvent[int](errors.New("ignored")))
	h.closeStream()

	waitSubDone(t, h.sub)
	if got := h.onDone.Load(); got != 0 {
		t.Fatalf("OnDone calls = %d, want 0", got)
	}
}

func TestSubscription_OnDoneOnClose(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.send(dataEvent(1))
	expectData(t, h, 1)
	h.closeStream()

	select {
	case <-h.doneCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for OnDone")
	}
	waitSubDone(t, h.sub)

	if got := h.onDone.Load(); got != 1 {
		t.Fatalf("OnDone calls = %d, want 1", got)
	}
}

func TestSubscription_NoDoneOnCancel(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.sub.Cancel()
	waitSubDone(t, h.sub)
	time.Sleep(20 * time.Millisecond)

	if got := h.onDone.Load(); got != 0 {
		t.Fatalf("OnDone calls = %d, want 0", got)
	}
	if got := h.canceled.Load(); got != 1 {
		t.Fatalf("teardown calls = %d, want 1", got)
	}
}

func TestSubscription_CancelIdempotent(t *testing.T) {
	h := newSubHarness[int](t, nil)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.sub.Cancel()
		}()
	}
	wg.Wait()
	waitSubDone(t, h.sub)

	if got := h.canceled.Load(); got != 1 {
		t.Fatalf("teardown calls = %d, want 1", got)
	}
}

func TestSubscription_ReentrantCancelFromOnCancel(t *testing.T) {
	var sub *Subscription[int]
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.teardown = func() { sub.Cancel() }
	})
	sub = h.sub

	sub.Cancel()
	waitSubDone(t, h.sub)
}

func TestSubscription_CancelStopsDelivery(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.send(dataEvent(1))
	expectData(t, h, 1)

	h.sub.Cancel()
	waitSubDone(t, h.sub)

	h.send(dataEvent(2))
	expectNoData(t, h)
}

func TestSubscription_CancelAndWait(t *testing.T) {
	h := newSubHarness[int](t, nil)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := h.sub.CancelAndWait(ctx); err != nil {
		t.Fatalf("CancelAndWait() = %v, want nil", err)
	}

	ctxDone, cancelDone := context.WithCancel(context.Background())
	cancelDone()
	if err := h.sub.CancelAndWait(ctxDone); err != nil {
		t.Fatalf("CancelAndWait() on canceled context = %v, want nil", err)
	}
}

func TestSubscription_CancelOnError(t *testing.T) {
	wantErr := errors.New("fatal")
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.cancelOnError = true
	})

	h.send(errorEvent[int](wantErr))
	select {
	case got := <-h.errCh:
		if !errors.Is(got, wantErr) {
			t.Fatalf("error = %v, want %v", got, wantErr)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for error")
	}

	waitSubDone(t, h.sub)
	if !errors.Is(h.sub.Err(), wantErr) {
		t.Fatalf("Err() = %v, want %v", h.sub.Err(), wantErr)
	}
	if got := h.onDone.Load(); got != 0 {
		t.Fatalf("OnDone calls = %d, want 0", got)
	}
	if got := h.canceled.Load(); got != 1 {
		t.Fatalf("teardown calls = %d, want 1", got)
	}

	h.send(dataEvent(2))
	expectNoData(t, h)
}

func TestSubscription_UnhandledError(t *testing.T) {
	var unhandled atomic.Int32
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.obs.OnError = nil
		cfg.unhandled = func(error) { unhandled.Add(1) }
	})

	h.send(errorEvent[int](errors.New("unhandled")))

	select {
	case err := <-h.errCh:
		t.Fatalf("OnError should not be called: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	if got := unhandled.Load(); got != 1 {
		t.Fatalf("unhandled calls = %d, want 1", got)
	}
}

func TestSubscription_InitialEvents(t *testing.T) {
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.initial = []Event[int]{dataEvent(1), dataEvent(2)}
	})

	expectData(t, h, 1)
	expectData(t, h, 2)

	h.closeStream()
	select {
	case <-h.doneCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for OnDone")
	}
}

func TestSubscription_PauseBuffersAndResumes(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.sub.Pause()
	if !h.sub.IsPaused() {
		t.Fatal("IsPaused() = false, want true")
	}

	h.send(dataEvent(1))
	h.send(dataEvent(2))
	expectNoData(t, h)

	h.sub.Resume()
	if h.sub.IsPaused() {
		t.Fatal("IsPaused() = true, want false")
	}

	expectData(t, h, 1)
	expectData(t, h, 2)
	if got := h.onPause.Load(); got != 1 {
		t.Fatalf("OnPause calls = %d, want 1", got)
	}
	if got := h.onResume.Load(); got != 1 {
		t.Fatalf("OnResume calls = %d, want 1", got)
	}
}

func TestSubscription_PauseIdempotent(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.sub.Pause()
	h.sub.Pause()
	h.sub.Resume()
	h.sub.Resume()

	if got := h.onPause.Load(); got != 1 {
		t.Fatalf("OnPause calls = %d, want 1", got)
	}
	if got := h.onResume.Load(); got != 1 {
		t.Fatalf("OnResume calls = %d, want 1", got)
	}
}

func TestSubscription_ResumeWithoutPause(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.sub.Resume()
	if h.sub.IsPaused() {
		t.Fatal("IsPaused() = true, want false")
	}
	if got := h.onResume.Load(); got != 0 {
		t.Fatalf("OnResume calls = %d, want 0", got)
	}
}

func TestSubscription_PauseBufferDropNewest(t *testing.T) {
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.pauseLimit = 2
		cfg.pausePolicy = DropNewest
	})

	h.sub.Pause()
	for i := 1; i <= 4; i++ {
		h.send(dataEvent(i))
	}
	h.sub.Resume()

	expectData(t, h, 1)
	expectData(t, h, 2)
	expectNoData(t, h)

	if got := h.sub.Dropped(); got != 2 {
		t.Fatalf("Dropped() = %d, want 2", got)
	}
}

func TestSubscription_PauseBufferDropOldest(t *testing.T) {
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.pauseLimit = 2
		cfg.pausePolicy = DropOldest
	})

	h.sub.Pause()
	for i := 1; i <= 3; i++ {
		h.send(dataEvent(i))
	}
	h.sub.Resume()

	expectData(t, h, 2)
	expectData(t, h, 3)
	expectNoData(t, h)

	if got := h.sub.Dropped(); got != 1 {
		t.Fatalf("Dropped() = %d, want 1", got)
	}
}

func TestSubscription_PauseBufferCancelSubscriber(t *testing.T) {
	h := newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.pauseLimit = 1
		cfg.pausePolicy = CancelSubscriber
	})

	h.sub.Pause()
	h.send(dataEvent(1))
	h.send(dataEvent(2))

	waitSubDone(t, h.sub)
	if !errors.Is(h.sub.Err(), ErrBackpressure) {
		t.Fatalf("Err() = %v, want ErrBackpressure", h.sub.Err())
	}
	if got := h.canceled.Load(); got != 1 {
		t.Fatalf("teardown calls = %d, want 1", got)
	}
}

func TestSubscription_PauseThenCancel(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.sub.Pause()
	h.send(dataEvent(1))
	h.sub.Cancel()
	waitSubDone(t, h.sub)

	if got := h.onDone.Load(); got != 0 {
		t.Fatalf("OnDone calls = %d, want 0", got)
	}
}

func TestSubscription_CloseWhilePausedDelaysDone(t *testing.T) {
	h := newSubHarness[int](t, nil)

	h.sub.Pause()
	h.send(dataEvent(1))
	h.closeStream()

	select {
	case <-h.doneCh:
		t.Fatal("OnDone called while paused")
	case <-time.After(50 * time.Millisecond):
	}

	h.sub.Resume()
	expectData(t, h, 1)
	select {
	case <-h.doneCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for OnDone after resume")
	}
}

func TestSubscription_ConcurrentPauseResume(t *testing.T) {
	h := newSubHarness[int](t, nil)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				h.sub.Pause()
			} else {
				h.sub.Resume()
			}
		}(i)
	}
	wg.Wait()

	h.sub.Resume()
	h.send(dataEvent(42))
	expectData(t, h, 42)
}

func TestSubscription_BackpressureBlock(t *testing.T) {
	var h *subHarness[int]
	h = newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.capacity = 1
		cfg.policy = Block
		cfg.obs.OnData = func(v int) {
			// Slow consumer: the first event occupies the worker.
			time.Sleep(20 * time.Millisecond)
			h.dataCh <- v
		}
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 3; i++ {
			h.send(dataEvent(i))
		}
	}()

	expectData(t, h, 0)
	expectData(t, h, 1)
	expectData(t, h, 2)

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("producer did not finish")
	}
}

func TestSubscription_DropOldestUnbufferedDropsNewest(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once

	var h *subHarness[int]
	h = newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.capacity = 0
		cfg.policy = DropOldest
		cfg.obs.OnData = func(v int) {
			once.Do(func() { close(started) })
			if v == 0 {
				<-gate
			}
			h.dataCh <- v
		}
	})

	waitFor(t, func() bool {
		h.sub.bufMu.Lock()
		defer h.sub.bufMu.Unlock()
		return h.sub.waiting
	})

	h.send(dataEvent(0))
	<-started
	h.send(dataEvent(1))
	close(gate)

	expectData(t, h, 0)
	expectNoData(t, h)
	if got := h.sub.Dropped(); got != 1 {
		t.Fatalf("Dropped() = %d, want 1", got)
	}
}

func TestSubscription_CancelAndWaitTimeout(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once

	var h *subHarness[int]
	h = newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.obs.OnData = func(v int) {
			once.Do(func() { close(started) })
			<-gate
			h.dataCh <- v
		}
	})

	h.send(dataEvent(1))
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := h.sub.CancelAndWait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CancelAndWait() = %v, want deadline exceeded", err)
	}

	close(gate)
	waitSubDone(t, h.sub)
}

func TestSubscription_PauseUnblocksBlockedPush(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once

	var h *subHarness[int]
	h = newSubHarness[int](t, func(cfg *subscriptionConfig[int]) {
		cfg.capacity = 1
		cfg.policy = Block
		cfg.obs.OnData = func(v int) {
			once.Do(func() { close(started) })
			if v == 0 {
				<-gate
			}
			h.dataCh <- v
		}
	})

	h.send(dataEvent(0))
	<-started
	h.send(dataEvent(1))

	sent := make(chan struct{})
	go func() {
		h.send(dataEvent(2))
		close(sent)
	}()

	// Give the producer goroutine a chance to reach the blocked push.
	time.Sleep(10 * time.Millisecond)
	h.sub.Pause()

	select {
	case <-sent:
	case <-time.After(2 * time.Second):
		t.Fatal("push remained blocked after Pause")
	}

	close(gate)
	h.sub.Resume()

	expectData(t, h, 0)
	expectData(t, h, 1)
	expectData(t, h, 2)
}

func TestSubscription_NilContext(t *testing.T) {
	h := newSubHarness[int](t, nil)
	//lint:ignore SA1012 nil context is part of the API contract
	if err := h.sub.CancelAndWait(nilContext()); err != nil {
		t.Fatalf("CancelAndWait(nil) = %v, want nil", err)
	}
}
