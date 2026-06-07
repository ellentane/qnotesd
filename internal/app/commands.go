package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "daemon":
		if err := runDaemon(ctx, stderr, args[1:]); err != nil {
			if errors.Is(err, context.Canceled) {
				return 0
			}
			fmt.Fprintf(stderr, "qnotesd daemon: %v\n", err)
			return 1
		}
		return 0
	case "migrate":
		if err := runMigrate(ctx, stdout, args[1:]); err != nil {
			fmt.Fprintf(stderr, "qnotesd migrate: %v\n", err)
			return 1
		}
		return 0
	case "doctor":
		configPath, rest, err := parseGlobal(args[1:])
		if err != nil || len(rest) != 0 {
			fmt.Fprintln(stderr, "qnotesd doctor: invalid arguments")
			return 2
		}
		result := runDoctor(ctx, stdout, configPath)
		if result > 0 {
			return result
		}
		return 0
	case "inspect":
		configPath, rest, err := parseGlobal(args[1:])
		if err != nil {
			fmt.Fprintf(stderr, "qnotesd inspect: %v\n", err)
			return 2
		}
		if err := runInspect(ctx, stdout, configPath, rest); err != nil {
			fmt.Fprintf(stderr, "qnotesd inspect: %v\n", err)
			return 1
		}
		return 0
	case "hook":
		return runHook(ctx, stdout, args[1:])
	case "complete":
		return runComplete(ctx, stdout, stderr, args[1:])
	case "observe":
		return runObserve(ctx, stdout, stderr, args[1:])
	case "install":
		return runInstall(ctx, stdout, stderr, args[1:])
	case "uninstall":
		return runUninstall(stdout, stderr, args[1:])
	default:
		usage(stderr)
		return 2
	}
}

func parseGlobal(args []string) (string, []string, error) {
	var configPath string
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-config" || arg == "--config":
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("%s requires a value", arg)
			}
			if configPath != "" {
				return "", nil, fmt.Errorf("config specified multiple times")
			}
			configPath = args[i+1]
			i++
		case strings.HasPrefix(arg, "-config="):
			if configPath != "" {
				return "", nil, fmt.Errorf("config specified multiple times")
			}
			configPath = strings.TrimPrefix(arg, "-config=")
		case strings.HasPrefix(arg, "--config="):
			if configPath != "" {
				return "", nil, fmt.Errorf("config specified multiple times")
			}
			configPath = strings.TrimPrefix(arg, "--config=")
		default:
			rest = append(rest, arg)
		}
	}
	return configPath, rest, nil
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: qnotesd <daemon|migrate|doctor|inspect|hook|complete|observe|install|uninstall> [-config path]")
}
