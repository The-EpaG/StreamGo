package streamgo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func FuzzControllerNoPanic(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 2, 3})
	f.Add([]byte{4, 4, 4, 0, 1, 2, 3, 5})

	f.Fuzz(func(t *testing.T, data []byte) {
		c := NewBroadcastController[int](WithBuffer(4), WithBackpressure(Block))
		sub, err := c.Stream().Listen(Observer[int]{OnData: func(int) {}}, WithObserverBuffer(256))
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		for _, b := range data {
			switch b % 6 {
			case 0:
				_ = c.Add(int(b))
			case 1:
				_ = c.AddError(errors.New("fuzz error"))
			case 2:
				sub.Pause()
			case 3:
				sub.Resume()
			case 4:
				sub.Cancel()
			case 5:
				_ = c.AddContext(context.Background(), int(b))
			}
		}

		sub.Resume()
		_ = c.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := c.Wait(ctx); err != nil {
			t.Fatalf("Wait() = %v", err)
		}
	})
}

func FuzzSingleSubscriptionOrdering(f *testing.F) {
	f.Add([]byte{0, 1, 0, 2, 0, 3, 0, 2})
	f.Add([]byte{2, 0, 2, 0, 3, 0, 3, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			data = data[:512]
		}

		c := NewStreamController[int](WithBuffer(4), WithBackpressure(Block))

		var (
			mu    sync.Mutex
			got   []int
			model []int
		)
		sub, err := c.Stream().Listen(Observer[int]{
			OnData: func(v int) {
				mu.Lock()
				got = append(got, v)
				mu.Unlock()
			},
		})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		for _, b := range data {
			switch b % 4 {
			case 0, 1:
				if err := c.Add(int(b)); err != nil {
					t.Fatalf("Add(%d) = %v", b, err)
				}
				model = append(model, int(b))
			case 2:
				sub.Pause()
			case 3:
				sub.Resume()
			}
		}

		sub.Resume()
		_ = c.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := c.Wait(ctx); err != nil {
			t.Fatalf("Wait() = %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(got) != len(model) {
			t.Fatalf("delivered %d events, want %d", len(got), len(model))
		}
		for i := range model {
			if got[i] != model[i] {
				t.Fatalf("event %d = %d, want %d", i, got[i], model[i])
			}
		}
	})
}
