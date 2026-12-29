package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/elevenetc/clarity/cli/internal/rpc"
)

// serve is the sidecar of the desktop app. It recovers interrupted tasks, answers requests on stdin and stops its
// agents like quitting the app when stdin ends or a signal arrives.
func serve(e env, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	stdio := flags.Bool("stdio", false, "")
	positional, err := parseInterspersed(flags, args)
	if err != nil {
		return err
	}
	if !*stdio || len(positional) > 0 {
		return usagef("Expected serve --stdio")
	}
	// The app may quit before the agents stop: writing to its closed pipe must not kill the process.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	server := rpc.New(e.home, func(message string) { fmt.Fprintln(e.stderr, message) })
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		if _, ok := <-signals; ok {
			server.Shutdown()
			os.Exit(0)
		}
	}()
	server.Recover()
	return server.Serve(e.stdin, e.stdout)
}
