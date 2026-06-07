package redact

import "regexp"

type pattern struct {
	re          *regexp.Regexp
	replacement string
}

var patterns = []pattern{
	{regexp.MustCompile(`sk-or-v1-[A-Za-z0-9_-]{16,}`), "[REDACTED_OPENROUTER_KEY]"},
	{regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`), "[REDACTED_OPENAI_KEY]"},
	{regexp.MustCompile(`ghp_[A-Za-z0-9_]{20,}`), "[REDACTED_GITHUB_TOKEN]"},
	{regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`), "[REDACTED_GITHUB_TOKEN]"},
	{regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{20,}`), "Bearer [REDACTED_TOKEN]"},
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), "[REDACTED_PRIVATE_KEY]"},
	{regexp.MustCompile(`(?m)^([A-Za-z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD)[A-Za-z0-9_]*\s*=\s*)(.+)$`), "${1}[REDACTED_SECRET]"},
}
