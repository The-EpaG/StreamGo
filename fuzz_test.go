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

func FuzzTransformPipeline(f *testing.F) {
	f.Add([]byte{1, 2, 2, 3, 4, 4, 5, 8, 8, 9})
	f.Add([]byte{0, 3, 6, 6, 9, 12})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256 {
			data = data[:256]
		}

		src := NewStreamController[int](WithBuffer(4))
		derived := Take(
			Distinct(
				Where(
					Map(src.Stream(), func(v int) int { return v + 1 }),
					func(v int) bool { return v%3 == 0 },
				),
			),
			3,
		)

		for _, b := range data {
			if err := src.Add(int(b)); err != nil {
				t.Fatalf("Add(%d) = %v", b, err)
			}
		}
		_ = src.Close()

		expected := make([]int, 0, 3)
		for _, b := range data {
			v := int(b) + 1
			if v%3 != 0 {
				continue
			}
			if len(expected) > 0 && expected[len(expected)-1] == v {
				continue
			}
			expected = append(expected, v)
			if len(expected) == 3 {
				break
			}
		}

		results := collectAll(derived)
		got := make([]int, 0, len(expected))
		for r := range results {
			if r.err != nil {
				t.Fatalf("unexpected error: %v", r.err)
			}
			got = append(got, r.value)
		}
		if len(got) != len(expected) {
			t.Fatalf("got %v, want %v", got, expected)
		}
		for i := range expected {
			if got[i] != expected[i] {
				t.Fatalf("got %v, want %v", got, expected)
			}
		}
	})
}

func FuzzTransformLifecycle(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 2, 3, 4, 0, 1})
	f.Add([]byte{4, 4, 4, 0, 0, 1, 2, 3})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 256 {
			data = data[:256]
		}

		src := NewBroadcastController[int](WithBuffer(4))
		derived := Map(src.Stream(), func(v int) int { return v * 2 })
		sub, err := derived.Listen(Observer[int]{OnData: func(int) {}})
		if err != nil {
			t.Fatalf("Listen() = %v", err)
		}

		for _, b := range data {
			switch b % 5 {
			case 0:
				_ = src.Add(int(b))
			case 1:
				_ = src.AddError(errors.New("transform fuzz error"))
			case 2:
				sub.Pause()
			case 3:
				sub.Resume()
			case 4:
				sub.Cancel()
			}
		}

		sub.Resume()
		_ = src.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := src.Wait(ctx); err != nil {
			t.Fatalf("Wait() = %v", err)
		}
		select {
		case <-sub.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("derived subscription did not finish")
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
