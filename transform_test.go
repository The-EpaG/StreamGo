package streamgo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMap_TransformsValues(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Map(src.Stream(), func(v int) string { return fmt.Sprintf("#%d", v) })

	col := newCollector[string](8)
	mustListen(t, derived, col.observer())

	_ = src.Add(1)
	_ = src.Add(2)

	if got := col.waitData(t); got != "#1" {
		t.Fatalf("data = %q, want %q", got, "#1")
	}
	if got := col.waitData(t); got != "#2" {
		t.Fatalf("data = %q, want %q", got, "#2")
	}

	_ = src.Close()
	col.waitDone(t)
}

func TestMap_PropagatesError(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Map(src.Stream(), func(v int) int { return v * 2 })

	col := newCollector[int](4)
	mustListen(t, derived, col.observer())

	want := errors.New("boom")
	_ = src.AddError(want)
	if got := col.waitErr(t); !errors.Is(got, want) {
		t.Fatalf("error = %v, want %v", got, want)
	}

	_ = src.Close()
	col.waitDone(t)
}

func TestMap_IsLazy(t *testing.T) {
	src := newTestController[int](t, false)
	_ = Map(src.Stream(), func(v int) int { return v * 2 })

	if src.HasListener() {
		t.Fatal("Map consumed the source before a listener attached")
	}

	col := newCollector[int](4)
	sub := mustListen(t, src.Stream(), col.observer())
	_ = src.Add(5)
	if got := col.waitData(t); got != 5 {
		t.Fatalf("data = %d, want 5", got)
	}
	sub.Cancel()
	_ = src.Close()
}

func TestMap_SourceAlreadyListened(t *testing.T) {
	src := newTestController[int](t, false)
	srcSub := mustListen(t, src.Stream(), Observer[int]{})
	defer srcSub.Cancel()

	derived := Map(src.Stream(), func(v int) int { return v })
	col := newCollector[int](2)
	mustListen(t, derived, col.observer())

	if got := col.waitErr(t); !errors.Is(got, ErrAlreadyListened) {
		t.Fatalf("error = %v, want ErrAlreadyListened", got)
	}
	col.waitDone(t)
}

func TestMap_CancelStopsSource(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Map(src.Stream(), func(v int) int { return v })

	col := newCollector[int](2)
	sub := mustListen(t, derived, col.observer())

	sub.Cancel()
	<-sub.Done()
	waitFor(t, func() bool { return !src.HasListener() })
	if !derived.c.IsClosed() {
		t.Fatal("derived stream should be closed after its last listener cancels")
	}
	_ = src.Close()
}

func TestWhere_FiltersValues(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Where(src.Stream(), func(v int) bool { return v%2 == 0 })

	col := newCollector[int](8)
	mustListen(t, derived, col.observer())

	for i := 1; i <= 6; i++ {
		_ = src.Add(i)
	}

	for _, want := range []int{2, 4, 6} {
		if got := col.waitData(t); got != want {
			t.Fatalf("data = %d, want %d", got, want)
		}
	}

	_ = src.Close()
	col.waitDone(t)
}

func TestTake_FirstN(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Take(src.Stream(), 2)

	col := newCollector[int](4)
	mustListen(t, derived, col.observer())

	for i := 1; i <= 5; i++ {
		_ = src.Add(i)
	}

	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}
	col.waitDone(t)

	waitFor(t, func() bool { return !src.HasListener() })
	if !derived.c.IsClosed() {
		t.Fatal("derived stream should be closed after Take limit")
	}
	_ = src.Close()
}

func TestTake_NonPositive(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Take(src.Stream(), 0)

	col := newCollector[int](2)
	mustListen(t, derived, col.observer())
	col.waitDone(t)
	col.expectNoData(t)

	if src.HasListener() {
		t.Fatal("Take(0) should not listen to the source")
	}
}

func TestTake_ForwardsErrorsBeforeLimit(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Take(src.Stream(), 1)

	results := collectAll(derived)

	wantErr := errors.New("boom")
	_ = src.AddError(wantErr)
	_ = src.Add(7)
	_ = src.Add(8)
	_ = src.Close()

	first := <-results
	if !errors.Is(first.err, wantErr) {
		t.Fatalf("first error = %v, want %v", first.err, wantErr)
	}
	second := <-results
	if second.err != nil || second.value != 7 {
		t.Fatalf("second = (%v, %v), want (7, nil)", second.value, second.err)
	}
	if _, ok := <-results; ok {
		t.Fatal("Take produced more values than expected")
	}
}

func TestDistinct_ConsecutiveDuplicates(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Distinct(src.Stream())

	results := collectAll(derived)

	for _, v := range []int{1, 1, 2, 2, 2, 1, 1, 3, 3} {
		_ = src.Add(v)
	}
	_ = src.Close()

	for _, want := range []int{1, 2, 1, 3} {
		r := <-results
		if r.err != nil || r.value != want {
			t.Fatalf("value = (%v, %v), want (%d, nil)", r.value, r.err, want)
		}
	}
	if _, ok := <-results; ok {
		t.Fatal("Distinct produced more values than expected")
	}
}

func TestDistinct_ErrorsDoNotResetLastValue(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Distinct(src.Stream())

	results := collectAll(derived)

	wantErr := errors.New("boom")
	_ = src.Add(1)
	_ = src.AddError(wantErr)
	_ = src.Add(1) // suppressed: consecutive duplicate around the error
	_ = src.Add(2)
	_ = src.Close()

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
		t.Fatal("Distinct produced more values than expected")
	}
}

func TestDistinctFunc_CustomEquality(t *testing.T) {
	src := newTestController[string](t, false)
	derived := DistinctFunc(src.Stream(), strings.EqualFold)

	col := newCollector[string](8)
	mustListen(t, derived, col.observer())

	for _, v := range []string{"Go", "go", "GO", "rust", "Rust"} {
		_ = src.Add(v)
	}
	_ = src.Close()

	if got := col.waitData(t); got != "Go" {
		t.Fatalf("data = %q, want %q", got, "Go")
	}
	if got := col.waitData(t); got != "rust" {
		t.Fatalf("data = %q, want %q", got, "rust")
	}
	col.waitDone(t)
	col.expectNoData(t)
}

func TestTransform_Chain(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Take(
		Distinct(
			Where(
				Map(src.Stream(), func(v int) int { return v * v }),
				func(v int) bool { return v%2 == 0 },
			),
		),
		2,
	)

	col := newCollector[int](8)
	mustListen(t, derived, col.observer())

	for _, v := range []int{1, 2, 3, 4, 5} {
		_ = src.Add(v)
	}

	if got := col.waitData(t); got != 4 {
		t.Fatalf("data = %d, want 4", got)
	}
	if got := col.waitData(t); got != 16 {
		t.Fatalf("data = %d, want 16", got)
	}
	col.waitDone(t)
	_ = src.Close()
}

func TestTransform_Broadcast(t *testing.T) {
	src := newTestController[int](t, true)
	derived := Map(src.Stream(), func(v int) int { return v * 10 })

	col1 := newCollector[int](4)
	col2 := newCollector[int](4)
	mustListen(t, derived, col1.observer())
	mustListen(t, derived, col2.observer())

	_ = src.Add(2)

	if got := col1.waitData(t); got != 20 {
		t.Fatalf("listener 1 = %d, want 20", got)
	}
	if got := col2.waitData(t); got != 20 {
		t.Fatalf("listener 2 = %d, want 20", got)
	}

	_ = src.Close()
	col1.waitDone(t)
	col2.waitDone(t)
}

func TestTransform_BroadcastLastCancelClosesDerived(t *testing.T) {
	src := newTestController[int](t, true)
	derived := Map(src.Stream(), func(v int) int { return v })

	sub1 := mustListen(t, derived, Observer[int]{})
	sub2 := mustListen(t, derived, Observer[int]{})

	sub1.Cancel()
	<-sub1.Done()
	if derived.c.IsClosed() {
		t.Fatal("derived stream closed while another listener was active")
	}

	sub2.Cancel()
	<-sub2.Done()
	waitFor(t, derived.c.IsClosed)
	waitFor(t, func() bool { return !src.HasListener() })

	_ = src.Close()
}

func TestTransform_PauseBuffers(t *testing.T) {
	src := newTestController[int](t, false)
	derived := Map(src.Stream(), func(v int) int { return v })

	col := newCollector[int](4)
	sub := mustListen(t, derived, col.observer())

	sub.Pause()
	_ = src.Add(1)
	_ = src.Add(2)
	col.expectNoData(t)

	sub.Resume()
	if got := col.waitData(t); got != 1 {
		t.Fatalf("data = %d, want 1", got)
	}
	if got := col.waitData(t); got != 2 {
		t.Fatalf("data = %d, want 2", got)
	}

	_ = src.Close()
	col.waitDone(t)
}

func TestTransform_ConcurrentCancel(t *testing.T) {
	src := newTestController[int](t, true)
	derived := Map(src.Stream(), func(v int) int { return v })

	for i := 0; i < 100; i++ {
		sub := mustListen(t, derived, Observer[int]{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); sub.Cancel() }()
		go func() { defer wg.Done(); sub.Cancel() }()
		wg.Wait()
		<-sub.Done()
	}
	_ = src.Close()
}

func TestTransform_NilArgumentsPanic(t *testing.T) {
	src := newTestController[int](t, false)

	tests := []struct {
		name string
		fn   func()
	}{
		{name: "Map nil stream", fn: func() { Map[int, int](nil, func(v int) int { return v }) }},
		{name: "Map nil function", fn: func() { Map[int, int](src.Stream(), nil) }},
		{name: "Where nil stream", fn: func() { Where[int](nil, func(int) bool { return true }) }},
		{name: "Where nil predicate", fn: func() { Where[int](src.Stream(), nil) }},
		{name: "Take nil stream", fn: func() { Take[int](nil, 1) }},
		{name: "DistinctFunc nil stream", fn: func() { DistinctFunc[int](nil, func(a, b int) bool { return a == b }) }},
		{name: "DistinctFunc nil equals", fn: func() { DistinctFunc[int](src.Stream(), nil) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected panic")
				}
			}()
			tt.fn()
		})
	}
}

func TestTransform_UnlistenedDoesNotLeak(t *testing.T) {
	src := NewStreamController[int]()
	_ = Map(src.Stream(), func(v int) int { return v })
	_ = src.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := src.Wait(ctx); err != nil {
		t.Fatalf("Wait() = %v", err)
	}
}
