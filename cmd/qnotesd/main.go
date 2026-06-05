package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "qnotesd is currently design-first. See docs/design-spec.md.")
	os.Exit(2)
}
