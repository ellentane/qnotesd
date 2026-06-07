package ids

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
)

var (
	mu      sync.Mutex
	entropy = ulid.Monotonic(rand.Reader, 0)
	idRe    = regexp.MustCompile(`^[a-z]+_[0-9A-HJKMNP-TV-Z]{26}$`)
)

func New(prefix string) string {
	mu.Lock()
	defer mu.Unlock()
	return fmt.Sprintf("%s_%s", prefix, ulid.MustNew(ulid.Timestamp(time.Now().UTC()), entropy).String())
}

func Valid(value string) bool {
	return idRe.MatchString(value)
}
