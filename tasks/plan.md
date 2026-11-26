# Implementation Plan: Modular Runtime Refactor

## Overview

Refactor the stream bridge into focused internal modules while preserving the
existing source, sink, DLQ, configuration, acknowledgment, retry, and
shutdown contracts. The result should make lifecycle orchestration, message
processing policy, and configuration loading independently understandable and
testable.

## Architecture Decisions

- Preserve the existing `source.Source`, `sink.Sink`, and `dlq.Writer`
  interfaces; they are narrow adapter seams with useful implementations.
- Introduce an internal processor module with an explicit processing outcome
  so retry, terminal-failure, DLQ, and acknowledgment policy is not embedded in
  worker lifecycle code.
- Keep shutdown ownership in the runtime module. A worker that is interrupted
  by shutdown must leave its delivery unacknowledged for replay.
- Split configuration by responsibility without changing JSON names, defaults,
  or validation behavior.
- Keep the legacy CLI runtime and public SDK separate; they have different
  lifecycle contracts and should not be coupled by a speculative abstraction.

## Task List

### Phase 1: Foundation

- [ ] Task 1: Record modular runtime refactor scope and acceptance criteria.
- [ ] Task 2: Split configuration types, loading, and environment expansion into
  focused files without behavior changes.

### Checkpoint: Foundation

- [ ] Unit tests, race tests, vet, and static analysis pass.
- [ ] Configuration compatibility tests pass.

### Phase 2: Runtime seams

- [ ] Task 3: Extract message processing policy into an explicit internal
  processor module with outcome-focused tests.
- [ ] Task 4: Extract worker and shutdown lifecycle into a runtime module and
  retain `Run` as a compatibility facade.

### Checkpoint: Runtime seams

- [ ] Existing bridge tests pass unchanged.
- [ ] New processor and lifecycle tests cover success, retry, DLQ, failure, and
  cancellation semantics.

### Phase 3: Composition and quality

- [ ] Task 5: Make legacy resource construction cleanup-safe and explicit.
- [ ] Task 6: Run the complete quality gate and perform a five-axis review.

### Checkpoint: Complete

- [ ] No behavior changes to delivery guarantees or CLI configuration.
- [ ] `go test -race ./...`, `go vet ./...`, staticcheck, and repository lint pass.
- [ ] Worktree contains only intentional changes.

## Risks and Mitigations

| Risk | Impact | Mitigation |
| --- | --- | --- |
| Acknowledgment timing changes during extraction | High | Preserve existing end-to-end tests and add outcome tests around interruption. |
| Shutdown closes a resource still used by a worker | High | Keep the current timeout rule in the runtime module and test it explicitly. |
| Configuration split changes defaults or decoding | Medium | Move code without changing field tags, defaults, or validation; run config tests. |
| Refactor only relocates complexity | Medium | Use a small processor interface and outcome type so lifecycle code no longer
  knows retry/DLQ details. |

## Open Questions

- Performance optimizations such as sink batching remain out of scope until
  reproducible adapter benchmarks identify a bottleneck.
- Metrics export and health endpoints remain separate follow-up work; this
  refactor will preserve existing logging/statistics behavior rather than add a
  new operational protocol.
