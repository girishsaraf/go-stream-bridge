package stream

import (
	"context"
	"errors"
	"fmt"

	"gostreambridge/internal/config"
	"gostreambridge/internal/dlq"
	"gostreambridge/internal/sink"
	"gostreambridge/internal/source"
)

type runtimeComponents struct {
	src source.Source
	dst sink.Sink
	dlq dlq.Writer
}

func buildComponents(ctx context.Context, opts Options, cfg config.Bridge) (runtimeComponents, error) {
	src, err := source.New(ctx, opts.UpstreamApp, opts.ConfigDir)
	if err != nil {
		return runtimeComponents{}, fmt.Errorf("create upstream source: %w", err)
	}

	dst, err := sink.New(ctx, opts.DownstreamApp, opts.ConfigDir)
	if err != nil {
		return runtimeComponents{}, errors.Join(
			fmt.Errorf("create downstream sink: %w", err),
			wrapClose("close upstream source", src.Close()),
		)
	}

	writer, err := dlq.New(cfg.DLQ)
	if err != nil {
		return runtimeComponents{}, errors.Join(
			fmt.Errorf("create dead-letter writer: %w", err),
			wrapClose("close upstream source", src.Close()),
			wrapClose("close downstream sink", dst.Close()),
		)
	}

	return runtimeComponents{src: src, dst: dst, dlq: writer}, nil
}
