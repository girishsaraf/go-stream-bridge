package stream

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"gostreambridge/internal/config"
	"gostreambridge/internal/dlq"
	"gostreambridge/internal/retry"
	"gostreambridge/internal/sink"
	"gostreambridge/internal/source"
)

type processOutcome uint8

const (
	outcomeInterrupted processOutcome = iota
	outcomeProcessed
	outcomeFailed
	outcomeDeadLettered
)

// messageProcessor owns the terminal delivery policy for one source message.
// Its interface deliberately returns an outcome separately from an error so
// lifecycle code does not need to understand retries or DLQ semantics.
type messageProcessor struct {
	sink sink.Sink
	dlq  dlq.Writer
	cfg  config.Bridge

	retry      retry.Policy
	isStopping func() bool
}

func newMessageProcessor(dst sink.Sink, writer dlq.Writer, cfg config.Bridge, runCtx context.Context) *messageProcessor {
	return &messageProcessor{
		sink:       dst,
		dlq:        writer,
		cfg:        cfg,
		retry:      retryPolicy(cfg.Retry),
		isStopping: func() bool { return runCtx.Err() != nil },
	}
}

func (p *messageProcessor) process(ctx context.Context, message source.Message) (processOutcome, error) {
	attempts := 0
	messageCtx, cancel := context.WithTimeout(ctx, p.cfg.MessageTimeout.Std())
	defer cancel()

	policy := p.retry
	policy.OnRetry = func(attempt int, err error) {
		log.Warn().
			Err(err).
			Str("source", message.Source).
			Str("topic", message.Topic).
			Str("queue", message.Queue).
			Int32("partition", message.Partition).
			Int64("offset", message.Offset).
			Int("attempt", attempt).
			Msg("downstream write failed; retrying")
	}
	policy.Abort = sink.IsPermanent

	err := policy.Do(messageCtx, func(ctx context.Context) error {
		attempts++
		return p.sink.Write(ctx, message.Value)
	})
	if err == nil {
		if ackErr := message.Ack(nil); ackErr != nil {
			return outcomeProcessed, fmt.Errorf("acknowledge processed message: %w", ackErr)
		}
		return outcomeProcessed, nil
	}

	// Shutdown interrupts the message without acknowledging it so the source
	// can replay it after restart.
	if p.isStopping() {
		return outcomeInterrupted, nil
	}

	terminalErr := fmt.Errorf("process %s message: %w", message.Source, err)
	if p.cfg.FailurePolicy != config.FailurePolicyDLQ {
		if ackErr := message.Ack(terminalErr); ackErr != nil {
			return outcomeFailed, errors.Join(terminalErr, fmt.Errorf("report failed message: %w", ackErr))
		}
		return outcomeFailed, terminalErr
	}

	record := dlq.Record{
		Source:      message.Source,
		Topic:       message.Topic,
		Partition:   message.Partition,
		Offset:      message.Offset,
		Queue:       message.Queue,
		DeliveryTag: message.DeliveryTag,
		Attempts:    attempts,
		Error:       err.Error(),
		Timestamp:   time.Now().UTC(),
		Payload:     message.Value,
	}

	dlqCtx, dlqCancel := context.WithTimeout(ctx, p.cfg.MessageTimeout.Std())
	defer dlqCancel()

	if dlqErr := p.dlq.Write(dlqCtx, record); dlqErr != nil {
		// A DLQ write interrupted by shutdown is not a bridge failure; the
		// original message stays unacknowledged and will be replayed.
		if p.isStopping() {
			return outcomeInterrupted, nil
		}
		ackErr := message.Ack(terminalErr)
		return outcomeFailed, errors.Join(
			terminalErr,
			fmt.Errorf("write dead letter: %w", dlqErr),
			wrapClose("report failed message", ackErr),
		)
	}

	log.Warn().
		Str("source", message.Source).
		Str("topic", message.Topic).
		Str("queue", message.Queue).
		Int32("partition", message.Partition).
		Int64("offset", message.Offset).
		Int("attempts", attempts).
		Bool("permanent", sink.IsPermanent(err)).
		Msg("message written to dead-letter queue")

	if ackErr := message.Ack(nil); ackErr != nil {
		return outcomeDeadLettered, fmt.Errorf("acknowledge dead-lettered message: %w", ackErr)
	}
	return outcomeDeadLettered, nil
}
