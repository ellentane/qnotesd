package timeutil

import "time"

const RFC3339UTC = time.RFC3339Nano

func NowUTC() time.Time {
	return time.Now().UTC()
}

func FormatUTC(t time.Time) string {
	return t.UTC().Format(RFC3339UTC)
}

func ParseUTC(value string) (time.Time, error) {
	t, err := time.Parse(RFC3339UTC, value)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}
