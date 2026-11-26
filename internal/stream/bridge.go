// Package stream wires an upstream source to a downstream sink.
package stream

import (
	"context"
	"fmt"

	"github.com/rs/zerolog/log"

	"gostreambridge/internal/config"
)

// Options describes the bridge selected on the command line.
type Options struct {
	UpstreamApp   string
	DownstreamApp string
	ConfigDir     string
}

// StartStreamBridge constructs the configured source, sink, and dead-letter
// writer, then runs the bridge until the context is cancelled or a component
// fails.
func StartStreamBridge(ctx context.Context, opts Options) error {
	log.Info().
		Str("upstream", opts.UpstreamApp).
		Str("downstream", opts.DownstreamApp).
		Str("configDir", opts.ConfigDir).
		Msg("initializing stream bridge")

	runtimeCfg, err := config.LoadBridge(opts.ConfigDir)
	if err != nil {
		return fmt.Errorf("load runtime config: %w", err)
	}

	components, err := buildComponents(ctx, opts, runtimeCfg)
	if err != nil {
		return err
	}

	return Run(ctx, components.src, components.dst, runtimeCfg, components.dlq)
}
