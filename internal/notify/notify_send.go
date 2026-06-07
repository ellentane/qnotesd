package notify

import (
	"context"
	"os/exec"
	"time"
)

type Sender interface {
	Send(ctx context.Context, title, body string) error
}

type NotifySend struct {
	Timeout time.Duration
}

func (n NotifySend) Send(ctx context.Context, title, body string) error {
	if n.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, n.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "notify-send", title, body)
	return cmd.Run()
}
