package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/smalik2811/quill/internal/quill"
)

// run runs Quill until it fails or receives a termination signal.
func run(opts quill.Options) error {
	// These also apply when Quill is started by hand. The hard limits are in
	// packaging/quill.service, since Go cannot cap CPU use.
	runtime.GOMAXPROCS(quill.MaxCores)
	debug.SetMemoryLimit(quill.MemoryTarget)

	// Create a context cancelled on termination signals (SIGINT, SIGTERM, SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	// Run quill in a background goroutine so we can coordinate graceful shutdown
	errChan := make(chan error, 1)
	go func() {
		errChan <- quill.Run(ctx, opts)
	}()

	select {
	case err := <-errChan:
		if err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("quill exited with error: %w", err)
		}
	case <-ctx.Done():
		log.Println("Received termination signal, shutting down gracefully...")

		// Restore default handling, so that a second signal terminates immediately
		stop()

		const shutdownTimeout = 5 * time.Second
		select {
		case err := <-errChan:
			if err != nil && !errors.Is(err, context.Canceled) {
				return fmt.Errorf("quill exited with error during shutdown: %w", err)
			}
			log.Println("quill shut down gracefully.")
		case <-time.After(shutdownTimeout):
			log.Printf("Graceful shutdown timed out after %v, terminating forcefully.", shutdownTimeout)
			os.Exit(1)
		}
	}
	return nil
}
