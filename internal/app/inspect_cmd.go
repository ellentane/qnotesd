package app

import (
	"context"
	"io"

	"github.com/ellentane/qnotesd/internal/doctor"
	"github.com/ellentane/qnotesd/internal/inspect"
)

func runDoctor(ctx context.Context, stdout io.Writer, configPath string) int {
	result := doctor.Run(ctx, stdout, configPath)
	if result.Errors > 0 {
		return 1
	}
	return 0
}

func runInspect(ctx context.Context, stdout io.Writer, configPath string, args []string) error {
	return inspect.Run(ctx, stdout, configPath, args)
}
