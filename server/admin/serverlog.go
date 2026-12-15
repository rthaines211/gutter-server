package admin

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

// secretRe matches query/form style secrets so no log source can leak them.
var secretRe = regexp.MustCompile(`(?i)((?:api_key|apikey|token|password|secret)=)[^&\s"]+`)

type ServerLogLine struct {
	Time    time.Time `json:"time"`
	Message string    `json:"message"`
}

// LineRing is an io.Writer that keeps the last n complete lines written to it
// (the standard logger's output, teed in main).
type LineRing struct {
	mu      sync.Mutex
	n       int
	lines   []ServerLogLine
	partial string
}

func NewLineRing(n int) *LineRing { return &LineRing{n: n} }

func (r *LineRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.partial += string(p)
	for {
		i := strings.IndexByte(r.partial, '\n')
		if i < 0 {
			break
		}
		r.lines = append(r.lines, ServerLogLine{Time: time.Now(), Message: secretRe.ReplaceAllString(r.partial[:i], "${1}REDACTED")})
		r.partial = r.partial[i+1:]
	}
	// ponytail: copy-shift on overflow; fine at n=1000, use a real ring if n grows.
	if over := len(r.lines) - r.n; over > 0 {
		r.lines = append([]ServerLogLine(nil), r.lines[over:]...)
	}
	return len(p), nil
}

// Recent returns up to n lines, oldest first.
func (r *LineRing) Recent(n int) []ServerLogLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n > len(r.lines) {
		n = len(r.lines)
	}
	return append([]ServerLogLine{}, r.lines[len(r.lines)-n:]...)
}
