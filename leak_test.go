package streamgo

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestTransform_NoGoroutineLeak(t *testing.T) {
	baseline := runtime.NumGoroutine()

	for i := 0; i < 100; i++ {
		src := NewBroadcastController[int](WithBuffer(4))
		derived := Map(src.Stream(), func(v int) int { return v * 2 })
		sub := mustListen(t, derived, Observer[int]{})

		_ = src.Add(1)
		sub.Cancel()
		<-sub.Done()
		_ = src.Close()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := src.Wait(ctx); err != nil {
			cancel()
			t.Fatalf("iteration %d: Wait() = %v", i, err)
		}
		cancel()
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		current := runtime.NumGoroutine()
		if current <= baseline+3 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutine leak: current = %d, baseline = %d", current, baseline)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestController_NoGoroutineLeak(t *testing.T) {
	baseline := runtime.NumGoroutine()

	for i := 0; i < 100; i++ {
		c := NewBroadcastController[int](WithBuffer(4))
		col := newCollector[int](64)
		sub := mustListen(t, c.Stream(), col.observer())

		for j := 0; j < 10; j++ {
			if err := c.Add(j); err != nil {
				t.Fatalf("Add(%d) = %v", j, err)
			}
		}
		_ = c.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := c.Wait(ctx); err != nil {
			cancel()
			t.Fatalf("iteration %d: Wait() = %v", i, err)
		}
		cancel()
		<-sub.Done()
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		current := runtime.NumGoroutine()
		if current <= baseline+3 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutine leak: current = %d, baseline = %d", current, baseline)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
