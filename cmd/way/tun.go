package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/signal"
	"syscall"

	"way/tunnel"
)

func parseTunArgs(args []string) (proxy string, endpoints []string, err error) {
	if len(args) < 3 || args[0] != "--proxy" || args[2] == "" {
		return "", nil, errors.New("missing tunnel proxy or server endpoint")
	}
	addr, err := netip.ParseAddrPort(args[1])
	if err != nil || addr.Addr().String() != "127.0.0.1" || addr.Port() == 0 {
		return "", nil, errors.New("invalid local Way proxy address")
	}
	return addr.String(), args[2:], nil
}

func serveTun(args []string, input io.Reader, output io.Writer) (err error) {
	proxy, endpoints, err := parseTunArgs(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	closed := make(chan struct{})
	go func() { io.Copy(io.Discard, input); close(closed) }()
	manager := tunnel.New()
	if err := manager.Start(endpoints[0], proxy, endpoints[1:]...); err != nil {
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
