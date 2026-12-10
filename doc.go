// Package streamgo provides Dart-style streams for Go.
//
// A [StreamController] owns the lifecycle of a stream: producers call
// [StreamController.Add] and [StreamController.AddError], consumers call
// [Stream.Listen]. Controllers created with [NewStreamController] are
// single-subscription, while [NewBroadcastController] creates broadcast
// controllers that deliver every event to all active listeners.
//
// # Delivery guarantees
//
// If Add returns nil, the event was accepted and will be delivered to every
// active subscriber before the corresponding OnDone callback. Events are
// delivered in the order in which the controller accepts them; per-producer
// order is preserved.
//
// # Lifecycle
//
// Add and AddError return [ErrClosed] after Close. Close is non-blocking: it
// stops accepting events, but queued events and callbacks may still be in
// flight. Use [StreamController.Wait] with a context to wait for completion.
// This makes it safe to call Close from inside a listener callback.
//
// # Backpressure
//
// By default a full subscriber queue blocks the dispatcher (Backpressure
// Block). DropNewest, DropOldest and CancelSubscriber provide lossy or
// fail-fast alternatives. AddContext lets the producer bound how long it
// waits for the controller to accept an event.
//
// # Iterators and transformations
//
// Stream.All and Stream.ForEach consume a stream with Go iterators. Map,
// Where, Take, Distinct and DistinctFunc build lazy derived streams that
// forward errors and completion and match the source's single-subscription or
// broadcast nature.
//
// # Differences from Dart
//
// StreamGo is intentionally asynchronous: there is no synchronous controller,
// errors do not carry stack traces, and unhandled errors are routed to an
// optional handler instead of a Zone. Pause and pre-listen buffers are bounded
// by default (1024 events) to protect memory, while -1 keeps the unbounded
// Dart behaviour. See the README for the full parity table.
package streamgo
