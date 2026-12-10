package streamgo

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type collector[T any] struct {
	data     chan T
	errs     chan error
	done     chan struct{}
	doneOnce sync.Once
	onDone   atomic.Int32
}

func newCollector[T any](capacity int) *collector[T] {
	return &collector[T]{
		data: make(chan T, capacity),
		errs: make(chan error, capacity),
		done: make(chan struct{}),
	}
}

func (c *collector[T]) observer() Observer[T] {
	return Observer[T]{
		OnData:  func(v T) { c.data <- v },
		OnError: func(err error) { c.errs <- err },
		OnDone: func() {
			c.onDone.Add(1)
			c.doneOnce.Do(func() { close(c.done) })
		},
	}
}

func (c *collector[T]) waitData(t *testing.T) T {
	t.Helper()
	select {
	case v := <-c.data:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for data")
		var zero T
		return zero
	}
}

func (c *collector[T]) waitErr(t *testing.T) error {
	t.Helper()
	select {
	case err := <-c.errs:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error")
		return nil
	}
}

func (c *collector[T]) waitDone(t *testing.T) {
	t.Helper()
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for OnDone")
	}
}

func (c *collector[T]) expectNoData(t *testing.T) {
	t.Helper()
	select {
	case v := <-c.data:
		t.Fatalf("unexpected data %v", v)
	case <-time.After(50 * time.Millisecond):
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func nilContext() context.Context { return nil }

func newTestController[T any](t *testing.T, broadcast bool, opts ...ControllerOption) *StreamController[T] {
	t.Helper()
	var c *StreamController[T]
	if broadcast {
		c = NewBroadcastController[T](opts...)
	} else {
		c = NewStreamController[T](opts...)
	}
	t.Cleanup(func() {
		_ = c.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := c.Wait(ctx); err != nil {
			t.Errorf("controller did not finish: %v", err)
		}
	})
	return c
}

func mustListen[T any](t *testing.T, s *Stream[T], obs Observer[T], opts ...ListenOption) *Subscription[T] {
	t.Helper()
	sub, err := s.Listen(obs, opts...)
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	return sub
}

func TestController_AddDeliversData(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](8)
	mustListen(t, c.Stream(), col.observer())

	if err := c.Add(1); err != nil {
		t.Fatalf("Add(1) = %v", err)
	}
	if err := c.Add(2); err != nil {
		t.Fatalf("Add(2) = %v", err)
	}
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}

	_ = c.Close()
	col.waitDone(t)
}

func TestController_AddBeforeListenBuffers(t *testing.T) {
	c := newTestController[int](t, false)

	if err := c.Add(1); err != nil {
		t.Fatalf("Add(1) = %v", err)
	}
	if err := c.Add(2); err != nil {
		t.Fatalf("Add(2) = %v", err)
	}

	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())

	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}

	_ = c.Close()
	col.waitDone(t)
}

func TestController_AddAfterClose(t *testing.T) {
	c := newTestController[int](t, false)
	if err := c.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}

	if err := c.Add(1); !errors.Is(err, ErrClosed) {
		t.Fatalf("Add() = %v, want ErrClosed", err)
	}
	if err := c.AddError(errors.New("boom")); !errors.Is(err, ErrClosed) {
		t.Fatalf("AddError() = %v, want ErrClosed", err)
	}
}

func TestController_AddErrorNil(t *testing.T) {
	c := newTestController[int](t, false)
	if err := c.AddError(nil); !errors.Is(err, ErrNilError) {
		t.Fatalf("AddError(nil) = %v, want ErrNilError", err)
	}
}

func TestController_AddErrorDelivered(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](2)
	mustListen(t, c.Stream(), col.observer())

	want := errors.New("boom")
	if err := c.AddError(want); err != nil {
		t.Fatalf("AddError() = %v", err)
	}
	if got := col.waitErr(t); !errors.Is(got, want) {
		t.Fatalf("error = %v, want %v", got, want)
	}
}

func TestController_AddErrorAfterDataOrdering(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())

	want := errors.New("boom")
	_ = c.Add(1)
	_ = c.AddError(want)
	_ = c.Add(2)

	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitErr(t); !errors.Is(got, want) {
		t.Fatalf("error = %v, want %v", got, want)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
}

func TestController_AddContextAlreadyCanceled(t *testing.T) {
	c := newTestController[int](t, false)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := c.AddContext(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("AddContext() = %v, want context.Canceled", err)
	}

	col := newCollector[int](1)
	mustListen(t, c.Stream(), col.observer())
	_ = c.Close()
	col.waitDone(t)
	col.expectNoData(t)
}

func TestController_AddContextNil(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](1)
	mustListen(t, c.Stream(), col.observer())

	//lint:ignore SA1012 nil context is part of the API contract
	if err := c.AddContext(nilContext(), 7); err != nil {
		t.Fatalf("AddContext(nil) = %v", err)
	}
	if got := col.waitData(t); got != 7 {
		t.Fatalf("data = %d, want 7", got)
	}
}

func TestController_AddContextTimeout(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	c := newTestController[int](t, true)

	var once sync.Once
	sub := mustListen(t, c.Stream(), Observer[int]{
		OnData: func(int) {
			once.Do(func() { close(started) })
			<-gate
		},
	})
	defer sub.Cancel()

	if err := c.Add(1); err != nil {
		t.Fatalf("Add(1) = %v", err)
	}
	<-started
	if err := c.Add(2); err != nil {
		t.Fatalf("Add(2) = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.AddContext(ctx, 3); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AddContext() = %v, want deadline exceeded", err)
	}

	close(gate)
}

func TestController_CloseIdempotent(t *testing.T) {
	c := newTestController[int](t, false)

	if err := c.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close() = %v", err)
	}
	if !c.IsClosed() {
		t.Fatal("IsClosed() = false after Close")
	}
}

func TestController_CloseDeliversThenDone(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())

	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Close()

	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
	col.waitDone(t)
	if got := col.onDone.Load(); got != 1 {
		t.Fatalf("OnDone calls = %d, want 1", got)
	}
}

func TestController_CloseFromCallback(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(4))

	done := make(chan struct{})
	sub := mustListen(t, c.Stream(), Observer[int]{
		OnData: func(int) { _ = c.Close() },
		OnDone: func() { close(done) },
	})
	_ = sub

	if err := c.Add(1); err != nil {
		t.Fatalf("Add() = %v", err)
	}

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close from callback deadlocked")
	}
	if err := c.Add(2); !errors.Is(err, ErrClosed) {
		t.Fatalf("Add after Close = %v, want ErrClosed", err)
	}
}

func TestController_WaitTimeout(t *testing.T) {
	gate := make(chan struct{})
	c := NewStreamController[int]()
	sub := mustListen(t, c.Stream(), Observer[int]{OnData: func(int) { <-gate }})
	defer sub.Cancel()

	_ = c.Add(1)
	_ = c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := c.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait() = %v, want deadline exceeded", err)
	}

	close(gate)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if err := c.Wait(waitCtx); err != nil {
		t.Fatalf("Wait() after release = %v", err)
	}
}

func TestController_ClosePausedDelaysDone(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](4)
	sub := mustListen(t, c.Stream(), col.observer())

	sub.Pause()
	_ = c.Add(1)
	_ = c.Close()

	select {
	case <-col.done:
		t.Fatal("OnDone should be delayed while paused")
	case <-time.After(50 * time.Millisecond):
	}

	sub.Resume()
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	col.waitDone(t)
}

func TestController_CloseNeverListenedKeepsPending(t *testing.T) {
	c := newTestController[int](t, false)
	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Close()

	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())

	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
	col.waitDone(t)
}

func TestController_CloseWithoutListeners(t *testing.T) {
	c := newTestController[int](t, false)
	_ = c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		t.Fatalf("Wait() = %v", err)
	}
}

func TestController_PreListenBufferOverflow(t *testing.T) {
	c := newTestController[int](t, false, WithPreListenBuffer(2))
	_ = c.Add(1)
	_ = c.Add(2)
	if err := c.Add(3); !errors.Is(err, ErrBackpressure) {
		t.Fatalf("Add(3) = %v, want ErrBackpressure", err)
	}

	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
}

func TestController_SingleSecondListen(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](1)
	sub := mustListen(t, c.Stream(), col.observer())

	if _, err := c.Stream().Listen(Observer[int]{}); !errors.Is(err, ErrAlreadyListened) {
		t.Fatalf("second Listen() = %v, want ErrAlreadyListened", err)
	}

	sub.Cancel()
	if _, err := c.Stream().Listen(Observer[int]{}); !errors.Is(err, ErrAlreadyListened) {
		t.Fatalf("Listen after cancel = %v, want ErrAlreadyListened", err)
	}
}

func TestController_BroadcastMultipleListeners(t *testing.T) {
	c := newTestController[int](t, true)
	col1 := newCollector[int](4)
	col2 := newCollector[int](4)
	mustListen(t, c.Stream(), col1.observer())
	mustListen(t, c.Stream(), col2.observer())

	_ = c.Add(42)

	if got := col1.waitData(t); got != 42 {
		t.Fatalf("col1 = %d, want 42", got)
	}
	if got := col2.waitData(t); got != 42 {
		t.Fatalf("col2 = %d, want 42", got)
	}
}

func TestController_BroadcastLateListener(t *testing.T) {
	c := newTestController[int](t, true)
	col1 := newCollector[int](4)
	mustListen(t, c.Stream(), col1.observer())

	_ = c.Add(1)
	if got := col1.waitData(t); got != 1 {
		t.Fatalf("col1 = %d, want 1", got)
	}

	col2 := newCollector[int](4)
	mustListen(t, c.Stream(), col2.observer())
	_ = c.Add(2)

	if got := col1.waitData(t); got != 2 {
		t.Fatalf("col1 = %d, want 2", got)
	}
	if got := col2.waitData(t); got != 2 {
		t.Fatalf("col2 = %d, want 2", got)
	}
}

func TestController_MaxSubscribers(t *testing.T) {
	c := newTestController[int](t, true, WithMaxSubscribers(1))
	mustListen(t, c.Stream(), Observer[int]{})

	if _, err := c.Stream().Listen(Observer[int]{}); !errors.Is(err, ErrTooManySubscribers) {
		t.Fatalf("Listen() = %v, want ErrTooManySubscribers", err)
	}
}

func TestController_MaxSubscribersUnlimited(t *testing.T) {
	c := newTestController[int](t, true)
	subs := make([]*Subscription[int], 0, 200)
	for i := 0; i < 200; i++ {
		subs = append(subs, mustListen(t, c.Stream(), Observer[int]{}))
	}
	for _, sub := range subs {
		sub.Cancel()
	}
	for _, sub := range subs {
		<-sub.Done()
	}
}

func TestController_WaitNilContextOnClosedController(t *testing.T) {
	c := newTestController[int](t, false)
	_ = c.Close()

	//lint:ignore SA1012 nil context is part of the API contract
	if err := c.Wait(nilContext()); err != nil {
		t.Fatalf("Wait(nil) = %v, want nil", err)
	}
}

func TestController_AddErrorContextCanceled(t *testing.T) {
	c := newTestController[int](t, false)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := c.AddErrorContext(ctx, errors.New("boom")); !errors.Is(err, context.Canceled) {
		t.Fatalf("AddErrorContext() = %v, want context.Canceled", err)
	}
}

func TestController_ListenAfterCloseBroadcast(t *testing.T) {
	c := newTestController[int](t, true)
	_ = c.Close()

	col := newCollector[int](1)
	mustListen(t, c.Stream(), col.observer())
	col.waitDone(t)
	col.expectNoData(t)
}

func TestController_ListenAfterCloseSingleReplays(t *testing.T) {
	c := newTestController[int](t, false)
	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Close()

	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
	col.waitDone(t)
}

func TestController_OnListenAndOnCancel(t *testing.T) {
	var onListen, onCancel atomic.Int32
	c := newTestController[int](t, true,
		WithOnListen(func() { onListen.Add(1) }),
		WithOnCancel(func() { onCancel.Add(1) }),
	)

	sub1 := mustListen(t, c.Stream(), Observer[int]{})
	sub2 := mustListen(t, c.Stream(), Observer[int]{})

	if got := onListen.Load(); got != 1 {
		t.Fatalf("OnListen calls = %d, want 1", got)
	}

	sub1.Cancel()
	sub2.Cancel()
	<-sub1.Done()
	<-sub2.Done()

	if got := onCancel.Load(); got != 2 {
		t.Fatalf("OnCancel calls = %d, want 2", got)
	}
}

func TestController_HasListener(t *testing.T) {
	c := newTestController[int](t, false)
	if c.HasListener() {
		t.Fatal("HasListener() = true before Listen")
	}

	sub := mustListen(t, c.Stream(), Observer[int]{})
	if !c.HasListener() {
		t.Fatal("HasListener() = false after Listen")
	}

	sub.Cancel()
	<-sub.Done()
	if c.HasListener() {
		t.Fatal("HasListener() = true after Cancel")
	}
}

func TestController_StreamIdentity(t *testing.T) {
	c := newTestController[int](t, false)
	first := c.Stream()
	second := c.Stream()
	if first != second {
		t.Fatal("Stream() returned different pointers")
	}
}

func TestController_UnhandledErrorHandler(t *testing.T) {
	var unhandled atomic.Int32
	c := newTestController[int](t, false, WithUnhandledErrorHandler(func(error) { unhandled.Add(1) }))
	col := newCollector[int](1)
	mustListen(t, c.Stream(), Observer[int]{
		OnData:  func(v int) { col.data <- v },
		OnDone:  col.observer().OnDone,
		OnError: nil,
	})

	_ = c.AddError(errors.New("unhandled"))
	_ = c.Add(1)
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := unhandled.Load(); got != 1 {
		t.Fatalf("unhandled calls = %d, want 1", got)
	}
}

func TestController_CancelOnError(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](1)
	sub := mustListen(t, c.Stream(), col.observer(), WithCancelOnError(true))

	want := errors.New("fatal")
	_ = c.AddError(want)
	if got := col.waitErr(t); !errors.Is(got, want) {
		t.Fatalf("error = %v, want %v", got, want)
	}
	<-sub.Done()
	if !errors.Is(sub.Err(), want) {
		t.Fatalf("Err() = %v, want %v", sub.Err(), want)
	}
	if got := col.onDone.Load(); got != 0 {
		t.Fatalf("OnDone calls = %d, want 0", got)
	}
}

func TestController_ObserverBufferOverride(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(0))
	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer(), WithObserverBuffer(4))

	_ = c.Add(1)
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
}

func TestController_BackpressureBlock(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(1), WithBackpressure(Block))
	col := newCollector[int](16)
	mustListen(t, c.Stream(), col.observer())

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 8; i++ {
			_ = c.Add(i)
		}
	}()

	for i := 0; i < 8; i++ {
		if got := col.waitData(t); got != i {
			t.Fatalf("data = %d, want %d", got, i)
		}
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not finish")
	}
}

func TestController_BackpressureDropNewest(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once

	c := newTestController[int](t, true, WithBuffer(1), WithBackpressure(DropNewest))
	col := newCollector[int](8)
	sub := mustListen(t, c.Stream(), Observer[int]{
		OnData: func(v int) {
			once.Do(func() { close(started) })
			if v == 0 {
				<-gate
			}
			col.data <- v
		},
	})
	defer sub.Cancel()

	_ = c.Add(0)
	<-started
	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Add(3)

	waitFor(t, func() bool { return sub.Dropped() == 2 })
	close(gate)
	if got := col.waitData(t); got != 0 {
		t.Fatalf("data = %d, want 0", got)
	}
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	col.expectNoData(t)
	if got := sub.Dropped(); got != 2 {
		t.Fatalf("Dropped() = %d, want 2", got)
	}
}

func TestController_BackpressureDropOldest(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once

	c := newTestController[int](t, true, WithBuffer(1), WithBackpressure(DropOldest))
	col := newCollector[int](8)
	sub := mustListen(t, c.Stream(), Observer[int]{
		OnData: func(v int) {
			once.Do(func() { close(started) })
			if v == 0 {
				<-gate
			}
			col.data <- v
		},
	})
	defer sub.Cancel()

	_ = c.Add(0)
	<-started
	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Add(3)

	waitFor(t, func() bool { return sub.Dropped() == 2 })
	close(gate)
	if got := col.waitData(t); got != 0 {
		t.Fatalf("data = %d, want 0", got)
	}
	if got := col.waitData(t); got != 3 {
		t.Fatalf("data = %d, want 3", got)
	}
	col.expectNoData(t)
	if got := sub.Dropped(); got != 2 {
		t.Fatalf("Dropped() = %d, want 2", got)
	}
}

func TestController_BackpressureCancelSubscriber(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once

	c := newTestController[int](t, true, WithBuffer(1), WithBackpressure(CancelSubscriber))
	slow := newCollector[int](8)
	slowSub := mustListen(t, c.Stream(), Observer[int]{
		OnData: func(v int) {
			once.Do(func() { close(started) })
			if v == 0 {
				<-gate
			}
			slow.data <- v
		},
	})

	fast := newCollector[int](8)
	mustListen(t, c.Stream(), fast.observer(), WithObserverBuffer(8))

	_ = c.Add(0)
	<-started
	_ = c.Add(1)
	_ = c.Add(2)

	close(gate)

	if got := slow.waitData(t); got != 0 {
		t.Fatalf("slow data = %d, want 0", got)
	}
	<-slowSub.Done()
	if !errors.Is(slowSub.Err(), ErrBackpressure) {
		t.Fatalf("slow Err() = %v, want ErrBackpressure", slowSub.Err())
	}

	for i := 0; i < 3; i++ {
		if got := fast.waitData(t); got != i {
			t.Fatalf("fast data = %d, want %d", got, i)
		}
	}
}

func TestController_PauseAtControllerLevel(t *testing.T) {
	c := newTestController[int](t, false)
	col := newCollector[int](4)
	sub := mustListen(t, c.Stream(), col.observer())

	sub.Pause()
	_ = c.Add(1)
	_ = c.Add(2)
	col.expectNoData(t)

	sub.Resume()
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
}

func TestController_ConcurrentAddClose(t *testing.T) {
	c := NewStreamController[int](WithBuffer(1024))
	col := newCollector[int](4096)
	mustListen(t, c.Stream(), col.observer())

	var wg sync.WaitGroup
	for p := 0; p < 4; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				_ = c.Add(i)
			}
		}()
	}

	time.Sleep(2 * time.Millisecond)
	_ = c.Close()
	wg.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		t.Fatalf("Wait() = %v", err)
	}
}

func TestController_ConcurrentListenClose(t *testing.T) {
	for i := 0; i < 100; i++ {
		c := NewStreamController[int]()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sub, err := c.Stream().Listen(Observer[int]{})
			if err == nil {
				sub.Cancel()
			}
		}()
		go func() {
			defer wg.Done()
			_ = c.Close()
		}()
		wg.Wait()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := c.Wait(ctx); err != nil {
			cancel()
			t.Fatalf("iteration %d: Wait() = %v", i, err)
		}
		cancel()
	}
}

func TestController_ConcurrentCancelClose(t *testing.T) {
	for i := 0; i < 100; i++ {
		c := NewBroadcastController[int]()
		sub, err := c.Stream().Listen(Observer[int]{})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sub.Cancel()
		}()
		go func() {
			defer wg.Done()
			_ = c.Close()
		}()
		wg.Wait()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := c.Wait(ctx); err != nil {
			cancel()
			t.Fatalf("iteration %d: Wait() = %v", i, err)
		}
		cancel()
	}
}

func TestController_BroadcastAllListenersReceive(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(8))
	const listeners = 4
	cols := make([]*collector[int], listeners)
	for i := range cols {
		cols[i] = newCollector[int](256)
		mustListen(t, c.Stream(), cols[i].observer())
	}

	const events = 200
	for i := 0; i < events; i++ {
		if err := c.Add(i); err != nil {
			t.Fatalf("Add(%d) = %v", i, err)
		}
	}
	_ = c.Close()

	for i, col := range cols {
		for j := 0; j < events; j++ {
			if got := col.waitData(t); got != j {
				t.Fatalf("listener %d data = %d, want %d", i, got, j)
			}
		}
		col.waitDone(t)
	}
}
