package streamgo

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func benchmarkController(b *testing.B, listeners, buffer int) {
	b.Helper()
	c := NewBroadcastController[int](WithBuffer(buffer), WithMaxSubscribers(listeners))
	for i := 0; i < listeners; i++ {
		if _, err := c.Stream().Listen(Observer[int]{OnData: func(int) {}}); err != nil {
			b.Fatalf("Listen() = %v", err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := c.Add(i); err != nil {
			b.Fatalf("Add() = %v", err)
		}
	}
	b.StopTimer()
	_ = c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		b.Fatalf("Wait() = %v", err)
	}
}

func BenchmarkControllerAddSingle(b *testing.B) {
	benchmarkController(b, 1, 0)
}

func BenchmarkControllerAddBroadcast8(b *testing.B) {
	benchmarkController(b, 8, 0)
}

func BenchmarkControllerAddBroadcast8Buffered(b *testing.B) {
	benchmarkController(b, 8, 64)
}

func BenchmarkListen(b *testing.B) {
	c := NewBroadcastController[int]()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sub, err := c.Stream().Listen(Observer[int]{})
		if err != nil {
			b.Fatalf("Listen() = %v", err)
		}
		sub.Cancel()
	}
	b.StopTimer()
	_ = c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		b.Fatalf("Wait() = %v", err)
	}
}

func BenchmarkStreamAll(b *testing.B) {
	const events = 1000
	for i := 0; i < b.N; i++ {
		c := NewStreamController[int]()
		go func() {
			for j := 0; j < events; j++ {
				_ = c.Add(j)
			}
			_ = c.Close()
		}()
		count := 0
		seq := c.Stream().All()
		for range seq { //nolint:errcheck // All returns iter.Seq2, not an error
			count++
		}
		if count != events {
			b.Fatalf("received %d events, want %d", count, events)
		}
	}
}

func ExampleNewStreamController() {
	c := NewStreamController[int]()
	if _, err := c.Stream().ListenFuncs(func(v int) {
		fmt.Println(v)
	}, nil); err != nil {
		fmt.Println(err)
		return
	}

	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		fmt.Println(err)
	}

	// Output:
	// 1
	// 2
}

func ExampleNewBroadcastController() {
	c := NewBroadcastController[int]()
	if _, err := c.Stream().ListenFuncs(func(v int) {
		fmt.Println(v)
	}, nil); err != nil {
		fmt.Println(err)
		return
	}

	_ = c.Add(7)
	_ = c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		fmt.Println(err)
	}

	// Output:
	// 7
}

func ExampleStream_All() {
	c := NewStreamController[int]()
	_ = c.Add(1)
	_ = c.Add(2)
	_ = c.Close()

	for value, err := range c.Stream().All() {
		if err != nil {
			continue
		}
		fmt.Println(value)
	}

	// Output:
	// 1
	// 2
}

func ExampleStreamController_AddError() {
	c := NewStreamController[int]()
	if _, err := c.Stream().ListenFuncs(nil, func(err error) {
		fmt.Println("error:", err)
	}); err != nil {
		fmt.Println(err)
		return
	}

	_ = c.AddError(fmt.Errorf("boom"))
	_ = c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.Wait(ctx)

	// Output:
	// error: boom
}

func ExampleSubscription_Pause() {
	c := NewStreamController[int]()
	sub, err := c.Stream().ListenFuncs(func(v int) {
		fmt.Println(v)
	}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}

	sub.Pause()
	_ = c.Add(1)
	fmt.Println("paused")
	sub.Resume()
	_ = c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.Wait(ctx)

	// Output:
	// paused
	// 1
}
