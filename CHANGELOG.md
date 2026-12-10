# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2026-12-10

Initial release.

### Added

- Dart-style single-subscription and broadcast stream controllers.
- `Observer` with `OnData`, `OnError` and `OnDone`.
- Subscription lifecycle: `Cancel`, `CancelAndWait`, `Pause`, `Resume`.
- Configurable backpressure: `Block`, `DropNewest`, `DropOldest`,
  `CancelSubscriber`.
- `context`-aware `AddContext` / `AddErrorContext`.
- `iter.Seq2` based consumption with `All` and `ForEach`.
- Lazy transformations: `Map`, `Where`, `Take`, `Distinct`, `DistinctFunc`.
- Bounded pause and pre-listen buffers (default 1024 events).
- Optional `OnListen`, `OnPause`, `OnResume` and `OnCancel` callbacks.
- Deterministic concurrency tests with `testing/synctest`, fuzz tests,
  benchmarks, compiled examples and goroutine leak checks.

### Guarantees

- If `Add` returns `nil`, the event is delivered to every active subscriber
  before its `OnDone`.
- `Close` is idempotent and non-blocking; use `Wait(ctx)` for completion.
- `Close` is safe to call from inside a listener callback.
- `Cancel` and `Pause`/`Resume` are safe for concurrent use.
- The default controller is single-subscription; broadcast is explicit.

### Notes

- Requires Go 1.25+.
- No runtime dependencies.
- Licensed under MIT.
