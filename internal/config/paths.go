package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func DefaultConfigPath() string {
	return filepath.Join(mustHomeDir(), ".config", "qnotesd", "config.toml")
}

func DefaultEnvPath() string {
	return filepath.Join(mustHomeDir(), ".config", "qnotesd", "env")
}

func mustHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	return home
}

func ExpandPath(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	if strings.Contains(path, "$") {
		return "", fmt.Errorf("environment variable expansion is not supported in path %q", path)
	}
	if path == "~" {
		path = mustHomeDir()
	} else if strings.HasPrefix(path, "~/") {
		path = filepath.Join(mustHomeDir(), path[2:])
	}
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		path = abs
	}
	return filepath.Clean(path), nil
}

func ExpandEnvPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("path is empty")
	}
	unresolved := ""
	expanded := os.Expand(path, func(key string) string {
		value, ok := os.LookupEnv(key)
		if !ok && unresolved == "" {
			unresolved = key
		}
		return value
	})
	if unresolved != "" {
		return "", fmt.Errorf("path contains unresolved environment variable %q", unresolved)
	}
	return expandCleanPath(expanded)
}

func expandCleanPath(path string) (string, error) {
	if path == "~" {
		path = mustHomeDir()
	} else if strings.HasPrefix(path, "~/") {
		path = filepath.Join(mustHomeDir(), path[2:])
	}
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		path = abs
	}
	return filepath.Clean(path), nil
}
