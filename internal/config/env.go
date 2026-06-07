package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

type Secrets struct {
	OpenRouterAPIKey string
	Values           map[string]string
}

func LoadSecrets(path string) (Secrets, error) {
	file, err := os.Open(path)
	if err != nil {
		return Secrets{}, err
	}
	defer file.Close()

	values := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return Secrets{}, fmt.Errorf("invalid env line for key %q", line)
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		values[key] = val
	}
	if err := scanner.Err(); err != nil {
		return Secrets{}, err
	}
	return Secrets{OpenRouterAPIKey: values["OPENROUTER_API_KEY"], Values: values}, nil
}
