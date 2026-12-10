# StreamGo

[![Go Reference](https://pkg.go.dev/badge/github.com/The-EpaG/StreamGo.svg)](https://pkg.go.dev/github.com/The-EpaG/StreamGo)
[![Go](https://img.shields.io/badge/go-1.25%2B-00ADD8?logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

StreamGo brings Dart-style streams to Go: typed events, single-subscription and
broadcast controllers, `onData` / `onError` / `onDone` callbacks, pause/resume,
cancellation, configurable backpressure, `context`-aware producers, iterators
and lazy transformations (`Map`, `Where`, `Take`, `Distinct`).

The package lives at the module root:

```go
import streamgo "github.com/The-EpaG/StreamGo"
```

## Installation

```bash
go get github.com/The-EpaG/StreamGo
```

Requires **Go 1.25+**.

## Quick start

```go
package main

import (
	"context"
	"fmt"
	"time"

	streamgo "github.com/The-EpaG/StreamGo"
)

func main() {
	controller := streamgo.NewStreamController[int]()
	stream := controller.Stream()

	stream.ListenFuncs(
		func(value int) { fmt.Println("data:", value) },
		func(err error) { fmt.Println("error:", err) },
	)

	_ = controller.Add(1)
	_ = controller.Add(2)
	_ = controller.AddError(fmt.Errorf("boom"))
	_ = controller.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := controller.Wait(ctx); err != nil {
		fmt.Println("wait:", err)
	}
}
```

Output:

```
data: 1
data: 2
error: boom
```

## Controllers

| Constructor | Semantics |
|---|---|
| `NewStreamController[T]()` | **Single-subscription**: one listener for the lifetime of the stream. Events added before `Listen` are buffered (up to `WithPreListenBuffer`, default 1024). |
| `NewBroadcastController[T]()` | **Broadcast**: many listeners. Events added while there are no listeners are discarded. |

```go
single := streamgo.NewStreamController[int]()
single.Add(1) // buffered until Listen

broadcast := streamgo.NewBroadcastController[int]()
broadcast.Stream().ListenFuncs(func(v int) { /* ... */ }, nil)
broadcast.Stream().ListenFuncs(func(v int) { /* ... */ }, nil)
broadcast.Add(2) // delivered to both
```

For a single-subscription stream, the second `Listen` returns
`streamgo.ErrAlreadyListened`, even after cancellation.

## Adding events

```go
err := controller.Add(42)                 // data event
err  = controller.AddError(errors.New("x")) // error event
err  = controller.AddContext(ctx, 42)     // bounded wait
```

`Add` and `AddError` now return errors instead of silently dropping events:

| Error | When |
|---|---|
| `ErrClosed` | The controller has been closed. |
| `ErrNilError` | `AddError(nil)` was called. |
| `ErrBackpressure` | A bounded pre-listen buffer is full. |
| `context.Canceled` / `context.DeadlineExceeded` | `AddContext`/`AddErrorContext` stopped waiting. |

If `Add` returns `nil`, the event has been accepted and will be delivered to
every active subscriber before its `OnDone`. Delivery itself is asynchronous:
`Add` returns when the controller accepts the event, not when callbacks finish.

## Callbacks

```go
sub, err := stream.Listen(streamgo.Observer[int]{
	OnData:  func(value int) { /* ... */ },
	OnError: func(err error) { /* ... */ },
	OnDone:  func() { /* stream finished */ },
})
```

`ListenFuncs(onData, onError)` is a shortcut for the common case.

Options:

- `WithCancelOnError(true)` cancels the subscription after the first error.
- `WithObserverBuffer(n)` overrides the queue capacity for a single listener.

If `OnError` is nil, errors are routed to `WithUnhandledErrorHandler` when
configured, otherwise ignored. `Subscription.Err()` reports the error that
terminated the subscription.

## Backpressure

Each subscription has its own bounded queue. The policy is configured on the
controller:

```go
controller := streamgo.NewBroadcastController[int](
	streamgo.WithBuffer(64),
	streamgo.WithBackpressure(streamgo.Block),
)
```

| Policy | Behaviour |
|---|---|
| `Block` (default) | The dispatcher waits for room. Lossless, but a slow subscriber slows the whole stream. |
| `DropNewest` | Discards the incoming event when the queue is full. |
| `DropOldest` | Discards the oldest queued event to make room. |
| `CancelSubscriber` | Terminates the slow subscription with `ErrBackpressure`; other listeners continue. |

`AddContext` bounds how long a producer waits for the controller to accept an
event. Use `WithBuffer(0)` for rendezvous-style delivery or a positive value to
absorb bursts.

## Pause and resume

```go
sub.Pause()
// events are buffered up to WithPauseBuffer (default 1024)
sub.Resume()
```

While paused, a subscription never blocks the rest of the stream. When the pause
buffer is full the incoming event is dropped and counted in `sub.Dropped()`.
`WithPauseBuffer(-1)` restores the unbounded Dart behaviour (use with care).

`Pause`/`Resume` are idempotent and safe for concurrent use. Closing a stream
while a subscription is paused delays its `OnDone` until `Resume`, matching
Dart.

## Closing and waiting

```go
_ = controller.Close() // non-blocking: stops accepting events

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
err := controller.Wait(ctx) // waits for queued events and callbacks
```

`Close` is safe to call from inside a callback. It never waits for callbacks, so
it cannot deadlock on the goroutine that is running them. `Wait` is the explicit
barrier.

After `Close`, additional `Add`/`AddError` calls return `ErrClosed`.

## Iterators

```go
for value, err := range stream.All() {
	if err != nil {
		// stream error
		continue
	}
	fmt.Println(value)
}
```

`All()` returns `iter.Seq2[T, error]`; breaking out of the loop cancels the
subscription. `ForEach(ctx, fn)` stops on the first error returned by `fn` or
when the context is done.

For a single-subscription stream, iterating consumes the only listener.

## Transformations

Derived streams are lazy: the source is listened to only when the first
listener attaches.

```go
// Stream[int] -> Stream[string]
labels := streamgo.Map(numbers, func(n int) string {
	return fmt.Sprintf("#%d", n)
})

// Stream[int] -> Stream[int]
evens := streamgo.Where(numbers, func(n int) bool {
	return n%2 == 0
})

// first three data events, then close
first := streamgo.Take(numbers, 3)

// skip consecutive duplicates: 1,1,2,2,1 -> 1,2,1
unique := streamgo.Distinct(events)

// custom equality for non-comparable types
caseInsensitive := streamgo.DistinctFunc(words, strings.EqualFold)
```

Semantics:

- `Map` transforms every data event and may change the type.
- `Where` drops data events that do not match the predicate.
- `Take(n)` forwards at most the first `n` **data** events. Errors encountered
  before the limit are forwarded. When the limit is reached, the source is
  unsubscribed and the derived stream closes. `n <= 0` produces an
  already-closed stream.
- `Distinct` drops **consecutive** duplicate data events. Errors are forwarded
  and do not reset the last value.
- Errors and normal completion propagate through every transformation.
- The derived stream has the same single-subscription/broadcast nature as its
  source and inherits buffer/backpressure settings.
- A transformed stream is **single-use**: once the source ends or its last
  listener is canceled, it is closed. Create a new transformation to listen
  again.

## Subscription lifecycle

```go
sub.Cancel()                     // idempotent, stops after the current callback
err := sub.CancelAndWait(ctx)    // waits for the current callback to finish
<-sub.Done()                     // closed when the subscription is finished
```

- `OnDone` fires exactly once on normal completion.
- `OnDone` does not fire on explicit cancellation.
- `WithCancelOnError` and `CancelSubscriber` terminate the subscription with an
  error and do not fire `OnDone`.

## API overview

### Controller

- `NewStreamController[T](opts...) *StreamController[T]`
- `NewBroadcastController[T](opts...) *StreamController[T]`
- `Stream() *Stream[T]`
- `Add(v T) error`, `AddContext(ctx, v) error`
- `AddError(err error) error`, `AddErrorContext(ctx, err) error`
- `Close() error`, `Wait(ctx) error`, `Done() <-chan struct{}`
- `IsClosed() bool`, `HasListener() bool`

### Stream

- `Listen(Observer[T], opts...) (*Subscription[T], error)`
- `ListenFuncs(onData, onError, opts...) (*Subscription[T], error)`
- `All() iter.Seq2[T, error]`, `ForEach(ctx, fn) error`

### Transformations

- `Map[T, U](src, fn) *Stream[U]`
- `Where(src, pred) *Stream[T]`
- `Take(src, n) *Stream[T]`
- `Distinct(src) *Stream[T]`, `DistinctFunc(src, equals) *Stream[T]`

### Subscription

- `Cancel()`, `CancelAndWait(ctx)`, `Pause()`, `Resume()`, `IsPaused()`
- `Done() <-chan struct{}`, `Err() error`, `Dropped() uint64`

### Options

- `WithBuffer(n)`, `WithBackpressure(p)`, `WithMaxSubscribers(n)`
- `WithPauseBuffer(n)`, `WithPreListenBuffer(n)`
- `WithUnhandledErrorHandler(fn)`
- `WithOnListen(fn)`, `WithOnPause(fn)`, `WithOnResume(fn)`, `WithOnCancel(fn)`
- `WithCancelOnError(bool)`, `WithObserverBuffer(n)`

## Differences from Dart

StreamGo follows Dart's semantics where Go allows it. Intentional differences:

| Aspect | Dart | StreamGo |
|---|---|---|
| `add` after close | `StateError` | `ErrClosed` |
| `addError` | error + optional `StackTrace` | `error` only |
| `close` | `Future` | `Close()` + `Wait(ctx)` / `Done()` |
| Unhandled errors | Zone handler | `WithUnhandledErrorHandler` |
| Synchronous controller | supported | not supported (callbacks are always async) |
| Pause / pre-listen buffers | unbounded | bounded by default (1024) |
| Stream transformations | many | `Map`, `Where`, `Take`, `Distinct` |

## Development

```bash
make test     # go test ./...
make race     # go test -race -shuffle=on
make stress   # go test -race -shuffle=on -count=100
make lint     # go vet + golangci-lint
make bench    # benchmarks
make fuzz     # 60s of fuzzing
make cover    # coverage report
```

The test suite includes deterministic concurrency tests based on
`testing/synctest`, race-detector runs, fuzz targets, benchmarks, compiled
examples and goroutine leak checks.

## License

MIT — see [LICENSE](LICENSE).
