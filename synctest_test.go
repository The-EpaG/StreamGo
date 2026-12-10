package streamgo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestSynctest_BackpressureDeliversEverything(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewBroadcastController[int](WithBuffer(0))

		var (
			mu  sync.Mutex
			got []int
		)
		sub, err := c.Stream().Listen(Observer[int]{
			OnData: func(v int) {
				time.Sleep(10 * time.Millisecond)
				mu.Lock()
				got = append(got, v)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		go func() {
			for i := 0; i < 50; i++ {
				if err := c.Add(i); err != nil {
					t.Errorf("Add(%d) = %v", i, err)
				}
			}
			_ = c.Close()
		}()

		<-c.Done()
		sub.Cancel()

		mu.Lock()
		defer mu.Unlock()
		if len(got) != 50 {
			t.Fatalf("delivered %d events, want 50", len(got))
		}
		for i, v := range got {
			if v != i {
				t.Fatalf("event %d = %d, want %d", i, v, i)
			}
		}
	})
}

func TestSynctest_WaitHonorsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewStreamController[int]()
		gate := make(chan struct{})
		sub, err := c.Stream().Listen(Observer[int]{OnData: func(int) { <-gate }})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		if err := c.Add(1); err != nil {
			t.Fatalf("Add() = %v", err)
		}
		_ = c.Close()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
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
		sub.Cancel()
	})
}

func TestSynctest_PauseBuffersWithoutBlockingOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewBroadcastController[int](WithBuffer(0))

		var (
			mu     sync.Mutex
			paused []int
			other  []int
		)

		pausedSub, err := c.Stream().Listen(Observer[int]{
			OnData: func(v int) {
				mu.Lock()
				paused = append(paused, v)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		if _, err := c.Stream().Listen(Observer[int]{
			OnData: func(v int) {
				mu.Lock()
				other = append(other, v)
				mu.Unlock()
			},
		}); err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		pausedSub.Pause()
		for i := 0; i < 5; i++ {
			if err := c.Add(i); err != nil {
				t.Fatalf("Add(%d) = %v", i, err)
			}
		}
		synctest.Wait()

		mu.Lock()
		if len(paused) != 0 {
			t.Fatalf("paused listener received %d events while paused", len(paused))
		}
		if len(other) != 5 {
			t.Fatalf("active listener received %d events, want 5", len(other))
		}
		mu.Unlock()

		pausedSub.Resume()
		synctest.Wait()

		mu.Lock()
		if len(paused) != 5 {
			t.Fatalf("paused listener received %d events after resume, want 5", len(paused))
		}
		mu.Unlock()

		_ = c.Close()
		<-c.Done()
	})
}

func TestSynctest_TakeStopsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := NewStreamController[int](WithBuffer(8))
		derived := Take(src.Stream(), 3)

		var (
			mu  sync.Mutex
			got []int
		)
		sub, err := derived.Listen(Observer[int]{
			OnData: func(v int) {
				mu.Lock()
				got = append(got, v)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		go func() {
			for i := 0; i < 10; i++ {
				if err := src.Add(i); err != nil {
					t.Errorf("Add(%d) = %v", i, err)
				}
			}
			_ = src.Close()
		}()

		<-sub.Done()
		mu.Lock()
		defer mu.Unlock()
		if len(got) != 3 {
			t.Fatalf("received %d events, want 3", len(got))
		}
		for i, v := range got {
			if v != i {
				t.Fatalf("event %d = %d, want %d", i, v, i)
			}
		}
	})
}

func TestSynctest_TransformBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := NewBroadcastController[int](WithBuffer(0))
		derived := Map(src.Stream(), func(v int) int { return v * 2 })

		var (
			mu  sync.Mutex
			got []int
		)
		sub, err := derived.Listen(Observer[int]{
			OnData: func(v int) {
				time.Sleep(5 * time.Millisecond)
				mu.Lock()
				got = append(got, v)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		go func() {
			for i := 0; i < 20; i++ {
				if err := src.Add(i); err != nil {
					t.Errorf("Add(%d) = %v", i, err)
				}
			}
			_ = src.Close()
		}()

		<-sub.Done()
		mu.Lock()
		defer mu.Unlock()
		if len(got) != 20 {
			t.Fatalf("received %d events, want 20", len(got))
		}
		for i, v := range got {
			if v != i*2 {
				t.Fatalf("event %d = %d, want %d", i, v, i*2)
			}
		}
	})
}

func TestSynctest_CloseFromCallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := NewBroadcastController[int](WithBuffer(1))

		sub, err := c.Stream().Listen(Observer[int]{
			OnData: func(int) { _ = c.Close() },
		})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		if err := c.Add(1); err != nil {
			t.Fatalf("Add() = %v", err)
		}
		<-c.Done()
		sub.Cancel()
	})
}
