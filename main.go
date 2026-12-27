// SPDX-License-Identifier: GPL-3.0-only

// Command waymark keeps DNS records pointed at a host's current address.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/joncbenderkh/waymark/internal/config"
)

// version is the source of truth for releases; the release tag mirrors it.
const version = "0.1.0"

const defaultConfigPath = "/etc/waymark/config.toml"

const (
	exitOK = iota
	exitFailure
	exitUsage
)

// errNotImplemented keeps a scaffold build from reporting success for work it
// did not do.
var errNotImplemented = errors.New("updating records is not implemented yet")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("waymark", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", defaultConfigPath, "path to the config file")
	showVersion := flags.Bool("version", false, "print the version and exit")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument: %q\n", flags.Arg(0))
		return exitUsage
	}

	logger := slog.New(slog.NewTextHandler(stderr, nil))

	if *showVersion {
		if _, err := fmt.Fprintln(stdout, version); err != nil {
			logger.Error("print version", "error", err)
			return exitFailure
		}
		return exitOK
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("load config", "error", err)
		return exitFailure
	}
	logger.Info("config loaded", "path", *configPath, "records", len(cfg.Records))

	logger.Error("update records", "error", errNotImplemented)
	return exitFailure
}
