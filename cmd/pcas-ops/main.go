// Command pcas-ops manages pinned Compose releases and live post-release smoke
// checks without requiring a Python runtime on the host.
package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := runMain(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runMain(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: pcas-ops <prepare|deploy|live-check|free-port> [flags] [args]")
	}
	switch args[0] {
	case "prepare":
		return runPrepareCLI(ctx, args[1:])
	case "deploy":
		return runDeployCLI(ctx, args[1:])
	case "live-check":
		return runLiveCheckCLI(ctx, args[1:])
	case "free-port":
		return runFreePort()
	default:
		return fmt.Errorf("unknown subcommand %q (expected prepare, deploy, live-check, or free-port)", args[0])
	}
}

func runFreePort() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, port)
	return err
}
