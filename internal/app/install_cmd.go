package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/ellentane/qnotesd/internal/install"
)

func runInstall(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "config path")
	binaryPath := fs.String("binary", "", "qnotesd binary path")
	all := fs.Bool("all", false, "install Codex hooks and systemd user unit")
	codexHooks := fs.Bool("codex-hooks", false, "install Codex hooks")
	systemdUser := fs.Bool("systemd-user", false, "install systemd user unit")
	enable := fs.Bool("enable", false, "enable systemd user unit")
	start := fs.Bool("start", false, "start systemd user unit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printInstallHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "qnotesd install: %v\n", err)
		return 2
	}
	if len(fs.Args()) != 0 {
		fmt.Fprintf(stderr, "qnotesd install: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *all {
		*codexHooks = true
		*systemdUser = true
	}
	if *enable || *start {
		*systemdUser = true
	}
	result, err := install.Run(ctx, install.Options{
		ConfigPath:  *configPath,
		BinaryPath:  *binaryPath,
		CodexHooks:  *codexHooks,
		SystemdUser: *systemdUser,
		Enable:      *enable,
		Start:       *start,
	})
	for _, line := range result.Lines {
		fmt.Fprintln(stdout, line)
	}
	if err != nil {
		fmt.Fprintf(stderr, "qnotesd install: %v\n", err)
		return 1
	}
	return 0
}

func runUninstall(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	all := fs.Bool("all", false, "remove Codex hooks and systemd user unit")
	codexHooks := fs.Bool("codex-hooks", false, "remove Codex hooks")
	systemdUser := fs.Bool("systemd-user", false, "remove systemd user unit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printUninstallHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "qnotesd uninstall: %v\n", err)
		return 2
	}
	if len(fs.Args()) != 0 {
		fmt.Fprintf(stderr, "qnotesd uninstall: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *all {
		*codexHooks = true
		*systemdUser = true
	}
	result, err := install.Uninstall(install.Options{
		CodexHooks:  *codexHooks,
		SystemdUser: *systemdUser,
	})
	for _, line := range result.Lines {
		fmt.Fprintln(stdout, line)
	}
	if err != nil {
		fmt.Fprintf(stderr, "qnotesd uninstall: %v\n", err)
		return 1
	}
	return 0
}

func printInstallHelp(stdout io.Writer) {
	_, _ = io.WriteString(stdout, `usage: qnotesd install [options]

Creates missing qnotesd config/env files, applies database migrations, and optionally installs Codex and systemd integration.

Options:
  -config path       config path, default ~/.config/qnotesd/config.toml
  -binary path       qnotesd binary path, default current executable
  -all               install Codex hooks and systemd user unit
  -codex-hooks       install managed ~/.codex/hooks.json entry and managed ~/.codex/AGENTS.md guidance
  -systemd-user      install managed ~/.config/systemd/user/qnotesd.service
  -enable            enable the systemd user service; implies -systemd-user
  -start             start the systemd user service; implies -systemd-user

Typical install:
  qnotesd install --all --enable --start
`)
}

func printUninstallHelp(stdout io.Writer) {
	_, _ = io.WriteString(stdout, `usage: qnotesd uninstall [options]

Removes only qnotesd-managed integration files. Config and SQLite data are left in place.

Options:
  -all               remove Codex hooks and systemd user unit
  -codex-hooks       remove managed qnotesd hook entries and managed qnotesd AGENTS.md guidance
  -systemd-user      stop, disable, and remove the managed qnotesd systemd user unit

Typical uninstall:
  qnotesd uninstall --all
`)
}
