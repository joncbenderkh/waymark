// SPDX-License-Identifier: GPL-3.0-only

// Command waymark keeps DNS records pointed at a host's current address.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/joncbenderkh/waymark/internal/address"
	"github.com/joncbenderkh/waymark/internal/config"
	"github.com/joncbenderkh/waymark/internal/credential"
	"github.com/joncbenderkh/waymark/internal/provider"
	"github.com/joncbenderkh/waymark/internal/update"
)

// version is the source of truth for releases; the release tag mirrors it.
const version = "0.1.0"

const defaultConfigPath = "/etc/waymark/config.toml"

const (
	exitOK = iota
	exitFailure
	exitUsage
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("waymark", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configPath := flags.String("config", defaultConfigPath, "path to the config file")
	dryRun := flags.Bool("dry-run", false, "log the changes without making them")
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

	updater := update.Updater{
		Provider: update.Once(func(name string) (provider.Provider, error) {
			return provider.New(name, credential.Get)
		}),
		Address: address.Lookup,
		Logger:  logger,
		DryRun:  *dryRun,
	}
	if failed := updater.Run(ctx, cfg.Records); failed > 0 {
		logger.Error("some records are not up to date", "failed", failed, "records", len(cfg.Records))
		return exitFailure
	}
	return exitOK
}
