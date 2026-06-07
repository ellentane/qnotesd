package ingest

import "time"

func ClampDebounce(d time.Duration) time.Duration {
	if d < 500*time.Millisecond {
		return 500 * time.Millisecond
	}
	return d
}
