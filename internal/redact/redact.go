package redact

func Text(input string) (string, error) {
	output := input
	for _, p := range patterns {
		output = p.re.ReplaceAllString(output, p.replacement)
	}
	return output, nil
}
