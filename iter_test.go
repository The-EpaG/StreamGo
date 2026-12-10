package streamgo

import (
	"context"
	"errors"
	"testing"
	"time"
)

type iterResult[T any] struct {
	value T
	err   error
}

func collectAll[T any](s *Stream[T]) <-chan iterResult[T] {
	ch := make(chan iterResult[T], 16)
	go func() {
		defer close(ch)
		for value, err := range s.All() {
			ch <- iterResult[T]{value: value, err: err}
		}
	}()
	return ch
}

func TestIterator_AllDataAndErrors(t *testing.T) {
	c := newTestController[int](t, false)
	wantErr := errors.New("boom")
	_ = c.Add(1)
	_ = c.AddError(wantErr)
	_ = c.Add(2)
	_ = c.Close()

	results := collectAll(c.Stream())

	first := <-results
	if first.err != nil || first.value != 1 {
		t.Fatalf("first = (%v, %v), want (1, nil)", first.value, first.err)
	}
	second := <-results
	if !errors.Is(second.err, wantErr) {
		t.Fatalf("second error = %v, want %v", second.err, wantErr)
	}
	third := <-results
	if third.err != nil || third.value != 2 {
		t.Fatalf("third = (%v, %v), want (2, nil)", third.value, third.err)
	}
	if _, ok := <-results; ok {
		t.Fatal("iterator produced more values than expected")
	}
}

func TestIterator_BreakCancels(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(4))

	first := make(chan struct{})
	go func() {
		seq := c.Stream().All()
		for range seq { //nolint:errcheck // All returns iter.Seq2, not an error
			close(first)
			break
		}
	}()

	waitFor(t, c.HasListener)
	if err := c.Add(1); err != nil {
		t.Fatalf("Add() = %v", err)
	}

	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("iterator did not yield the first value")
	}

	waitFor(t, func() bool { return !c.HasListener() })
}

func TestIterator_ForEachContextCanceled(t *testing.T) {
	c := newTestController[int](t, true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := c.Stream().ForEach(ctx, func(int) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ForEach() = %v, want context.Canceled", err)
	}
}

func TestIterator_ForEachFuncError(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(4))
	wantErr := errors.New("stop")

	result := make(chan error, 1)
	go func() {
		result <- c.Stream().ForEach(context.Background(), func(v int) error {
			if v == 1 {
				return wantErr
			}
			return nil
		})
	}()

	waitFor(t, c.HasListener)
	if err := c.Add(1); err != nil {
		t.Fatalf("Add() = %v", err)
	}

	select {
	case err := <-result:
		if !errors.Is(err, wantErr) {
			t.Fatalf("ForEach() = %v, want %v", err, wantErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ForEach did not return")
	}
}

func TestIterator_ForEachStreamError(t *testing.T) {
	c := newTestController[int](t, false)
	wantErr := errors.New("stream error")
	_ = c.AddError(wantErr)
	_ = c.Close()

	err := c.Stream().ForEach(context.Background(), func(int) error { return nil })
	if !errors.Is(err, wantErr) {
		t.Fatalf("ForEach() = %v, want %v", err, wantErr)
	}
}

func TestIterator_AllBroadcastWithOtherListener(t *testing.T) {
	c := newTestController[int](t, true, WithBuffer(4))

	results := collectAll(c.Stream())
	waitFor(t, c.HasListener)

	col := newCollector[int](4)
	mustListen(t, c.Stream(), col.observer())

	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Close()

	if got := col.waitData(t); got != 1 {
		t.Fatalf("collector data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("collector data = %d, want 2", got)
	}
	col.waitDone(t)

	if r := <-results; r.err != nil || r.value != 1 {
		t.Fatalf("iterator first = (%v, %v), want (1, nil)", r.value, r.err)
	}
	if r := <-results; r.err != nil || r.value != 2 {
		t.Fatalf("iterator second = (%v, %v), want (2, nil)", r.value, r.err)
	}
	if _, ok := <-results; ok {
		t.Fatal("iterator produced more values than expected")
	}
}

func TestIterator_AllClosedStream(t *testing.T) {
	c := newTestController[int](t, false)
	_ = c.Add(1)
	_ = c.Close()

	results := collectAll(c.Stream())
	if r := <-results; r.err != nil || r.value != 1 {
		t.Fatalf("result = (%v, %v), want (1, nil)", r.value, r.err)
	}
	if _, ok := <-results; ok {
		t.Fatal("iterator produced more values than expected")
	}
}

func TestIterator_AllAlreadyListened(t *testing.T) {
	c := newTestController[int](t, false)
	sub := mustListen(t, c.Stream(), Observer[int]{})
	defer sub.Cancel()

	var gotErr error
	for _, err := range c.Stream().All() {
		gotErr = err
	}
	if !errors.Is(gotErr, ErrAlreadyListened) {
		t.Fatalf("All() error = %v, want ErrAlreadyListened", gotErr)
	}
}
