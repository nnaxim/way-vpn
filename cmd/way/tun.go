package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"way/tunnel"
)

func serveTun(args []string, input io.Reader, output io.Writer) (err error) {
	if len(args) == 0 {
		return errors.New("missing tunnel endpoint")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	closed := make(chan struct{})
	go func() { io.Copy(io.Discard, input); close(closed) }()
	manager := tunnel.New()
	if err := manager.Start(args[0], "127.0.0.1:1080", args[1:]...); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, manager.Stop()) }()
	select {
	case <-closed:
		return nil
	default:
	}
	if _, err := fmt.Fprintln(output, "READY"); err != nil {
		return err
	}
	select {
	case <-closed:
	case <-ctx.Done():
	case <-manager.Done():
		return errors.New("tun2socks unexpectedly stopped")
	}
	return nil
}
