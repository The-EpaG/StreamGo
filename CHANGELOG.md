# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Dart-style single-subscription and broadcast stream controllers.
- `Observer` with `OnData`, `OnError` and `OnDone`.
- Subscription lifecycle: `Cancel`, `CancelAndWait`, `Pause`, `Resume`.
- Configurable backpressure: `Block`, `DropNewest`, `DropOldest`, `CancelSubscriber`.
- `context`-aware `AddContext` / `AddErrorContext`.
- `iter.Seq2` based consumption with `All` and `ForEach`.
- Lazy transformations: `Map`, `Where`, `Take`, `Distinct`, `DistinctFunc`.
- Bounded pause and pre-listen buffers (default 1024 events).
- Deterministic concurrency tests with `testing/synctest`, fuzz tests and benchmarks.

### Changed

- The package now lives at the module root (`github.com/The-EpaG/StreamGo`).
- `Close` is non-blocking; use `Wait(ctx)` to wait for completion.
- `Add` and `AddError` now return errors instead of silently dropping events.
- The default controller is single-subscription; use `NewBroadcastController` for
  the previous broadcast behaviour.
- Minimum supported Go version is 1.25.

### Removed

- `StreamWithBuffer`, `ForceClose`, exported `Subscriber`, exported
  `NewStreamSubscription` and the exported `Done` channel field.

### Fixed

- `sync.WaitGroup` misuse when `Listen` raced with `Close`.
- Deadlock when `Close` was called from inside a listener callback.
- Blocked producer could not be interrupted by cancelling a subscription.
- Data races and flaky `time.Sleep` based tests.
- Exported mutable `Done` channel.

### License

- Relicensed from GPL-3.0 to MIT.
