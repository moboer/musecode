package kernel

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// Logger is a structured logger that redacts secrets: any field whose key
// contains password/token/secret (case-insensitive) is never printed.
type Logger struct {
	mu  sync.Mutex
	out io.Writer
}

func NewLogger(out io.Writer) *Logger {
	if out == nil {
		out = os.Stdout
	}
	return &Logger{out: out}
}

func IsSecretKey(k string) bool {
	l := strings.ToLower(k)
	return strings.Contains(l, "password") || strings.Contains(l, "token") ||
		strings.Contains(l, "secret") || strings.Contains(l, "apikey") || strings.Contains(l, "api_key")
}

// RedactValue returns "***" for secret keys, the value otherwise.
func RedactValue(key string, v any) any {
	if IsSecretKey(key) {
		return "***"
	}
	return v
}

func (l *Logger) Log(level, msg string, fields map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s %s", time.Now().Format(time.RFC3339), level, msg)
	for k, v := range fields {
		fmt.Fprintf(&b, " %s=%v", k, RedactValue(k, v))
	}
	b.WriteByte('\n')
	_, _ = io.WriteString(l.out, b.String())
}

func (l *Logger) Info(msg string, f map[string]any)  { l.Log("INFO", msg, f) }
func (l *Logger) Warn(msg string, f map[string]any)  { l.Log("WARN", msg, f) }
func (l *Logger) Error(msg string, f map[string]any) { l.Log("ERROR", msg, f) }
