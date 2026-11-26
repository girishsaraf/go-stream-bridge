package stream

import (
	"context"
	"errors"
	"testing"

	"gostreambridge/internal/config"
	"gostreambridge/internal/sink"
)

func TestMessageProcessorReportsProcessedOutcome(t *testing.T) {
	message, ack := newAckMessage("ok")
	processor := newMessageProcessor(context.Background(), &fakeSink{}, nil, testRuntime())

	outcome, err := processor.process(context.Background(), message)
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if outcome != outcomeProcessed {
		t.Fatalf("outcome = %d, want processed", outcome)
	}
	if !ack.called || ack.err != nil {
		t.Fatalf("expected successful acknowledgement, called=%v err=%v", ack.called, ack.err)
	}
}

func TestMessageProcessorReportsDeadLetteredOutcome(t *testing.T) {
	message, ack := newAckMessage("poison")
	writer := &fakeDLQ{}
	cfg := testRuntime()
	cfg.FailurePolicy = config.FailurePolicyDLQ
	cfg.DLQ = config.DLQ{Type: config.DLQTypeFile, Path: "unused"}
	processor := newMessageProcessor(context.Background(), &fakeSink{
		writeFn: func(context.Context, []byte) error {
			return sink.Permanent(errors.New("invalid payload"))
		},
	}, writer, cfg)

	outcome, err := processor.process(context.Background(), message)
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if outcome != outcomeDeadLettered {
		t.Fatalf("outcome = %d, want dead-lettered", outcome)
	}
	if len(writer.records) != 1 || !ack.called || ack.err != nil {
		t.Fatalf("expected one durable DLQ write and successful acknowledgement")
	}
}

func TestMessageProcessorLeavesInterruptedMessageUnacknowledged(t *testing.T) {
	message, ack := newAckMessage("replay")
	runCtx, cancel := context.WithCancel(context.Background())
	cancel()
	processor := newMessageProcessor(runCtx, &fakeSink{
		writeFn: func(ctx context.Context, _ []byte) error {
			return ctx.Err()
		},
	}, nil, testRuntime())

	outcome, err := processor.process(runCtx, message)
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if outcome != outcomeInterrupted {
		t.Fatalf("outcome = %d, want interrupted", outcome)
	}
	if ack.called {
		t.Fatal("interrupted message must remain unacknowledged")
	}
}
