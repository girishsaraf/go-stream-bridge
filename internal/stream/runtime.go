package stream

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"

	"gostreambridge/internal/config"
	"gostreambridge/internal/dlq"
	"gostreambridge/internal/retry"
	"gostreambridge/internal/sink"
	"gostreambridge/internal/source"
)

// Run consumes from src and writes to dst. A fixed worker pool processes
// messages; the source is acknowledged only after a terminal outcome. All
// components are closed before Run returns.
func Run(ctx context.Context, src source.Source, dst sink.Sink, cfg config.Bridge, dlqWriter dlq.Writer) (err error) {
	validationErr := cfg.Validate()
	if validationErr != nil {
		return fmt.Errorf("invalid runtime config: %w", validationErr)
	}
	if cfg.FailurePolicy == config.FailurePolicyDLQ && dlqWriter == nil {
		return errors.New("failure policy dlq requires a dead-letter writer")
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	runtime := newRuntime(src, dst, dlqWriter, cfg, runCtx, cancel)
	consumeErr := runtime.consume(runCtx)
	err = runtime.shutdown(consumeErr)

	log.Info().
		Int64("processed", runtime.processed.Load()).
		Int64("failed", runtime.failed.Load()).
		Int64("deadLettered", runtime.deadLettered.Load()).
		Msg("stream bridge statistics")

	return err
}

type runtime struct {
	src source.Source
	dst sink.Sink
	dlq dlq.Writer
	cfg config.Bridge

	processor *messageProcessor
	runCtx    context.Context
	cancel    context.CancelFunc
	jobs      chan source.Message
	workers   sync.WaitGroup
	waitDone  chan struct{}

	failOnce sync.Once
	failMu   sync.Mutex
	failErr  error

	processed    atomic.Int64
	failed       atomic.Int64
	deadLettered atomic.Int64
}

func newRuntime(src source.Source, dst sink.Sink, writer dlq.Writer, cfg config.Bridge, runCtx context.Context, cancel context.CancelFunc) *runtime {
	r := &runtime{
		src:       src,
		dst:       dst,
		dlq:       writer,
		cfg:       cfg,
		runCtx:    runCtx,
		cancel:    cancel,
		jobs:      make(chan source.Message, cfg.Buffer),
		processor: newMessageProcessor(dst, writer, cfg, runCtx),
		waitDone:  make(chan struct{}),
	}
	for id := 0; id < cfg.Workers; id++ {
		r.workers.Add(1)
		go func(workerID int) {
			defer r.workers.Done()
			r.work(workerID)
		}(id)
	}
	go func() {
		r.workers.Wait()
		close(r.waitDone)
	}()
	return r
}

func (r *runtime) consume(ctx context.Context) error {
	log.Info().
		Int("workers", r.cfg.Workers).
		Int("buffer", r.cfg.Buffer).
		Dur("messageTimeout", r.cfg.MessageTimeout.Std()).
		Dur("shutdownTimeout", r.cfg.ShutdownTimeout.Std()).
		Str("failurePolicy", r.cfg.FailurePolicy).
		Msg("stream bridge started")

	err := r.src.Consume(ctx, func(message source.Message) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case r.jobs <- message:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	close(r.jobs)
	return err
}

func (r *runtime) work(workerID int) {
	log.Debug().Int("worker", workerID).Msg("worker started")
	defer log.Debug().Int("worker", workerID).Msg("worker stopped")

	for {
		select {
		case <-r.runCtx.Done():
			return
		case message, ok := <-r.jobs:
			if !ok {
				return
			}
			if r.runCtx.Err() != nil {
				return
			}
			outcome, err := r.processor.process(r.runCtx, message)
			r.record(outcome)
			if err != nil {
				r.fail(err)
			}
		}
	}
}

func (r *runtime) shutdown(consumeErr error) error {
	timer := time.NewTimer(r.cfg.ShutdownTimeout.Std())
	defer timer.Stop()

	select {
	case <-r.waitDone:
		err := errors.Join(withoutCancellation(consumeErr), r.failure())
		return errors.Join(
			err,
			wrapClose("close upstream source", r.src.Close()),
			wrapClose("close downstream sink", r.dst.Close()),
			wrapClose("close dead-letter writer", closeWriter(r.dlq)),
		)
	case <-timer.C:
		// A worker ignored cancellation. Leave the sink and DLQ open so we
		// never close resources another goroutine may still be using.
		return errors.Join(
			withoutCancellation(consumeErr),
			r.failure(),
			fmt.Errorf("shutdown timed out after %s waiting for in-flight messages", r.cfg.ShutdownTimeout.Std()),
			wrapClose("close upstream source", r.src.Close()),
		)
	}
}

func (r *runtime) record(outcome processOutcome) {
	switch outcome {
	case outcomeProcessed:
		r.processed.Add(1)
	case outcomeFailed:
		r.failed.Add(1)
	case outcomeDeadLettered:
		r.deadLettered.Add(1)
	}
}

func (r *runtime) fail(err error) {
	r.failOnce.Do(func() {
		r.failMu.Lock()
		r.failErr = err
		r.failMu.Unlock()
		r.cancel()
	})
}

func (r *runtime) failure() error {
	r.failMu.Lock()
	defer r.failMu.Unlock()
	return r.failErr
}

func retryPolicy(cfg config.RetryPolicy) retry.Policy {
	return retry.Policy{
		Attempts:  cfg.Attempts,
		BaseDelay: cfg.BaseDelay.Std(),
		MaxDelay:  cfg.MaxDelay.Std(),
	}
}

func withoutCancellation(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func wrapClose(operation string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func closeWriter(writer dlq.Writer) error {
	if writer == nil {
		return nil
	}
	return writer.Close()
}
