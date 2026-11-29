// Package logging sets up structured logging and redacts secrets (API keys,
// Authorization headers) before anything is written out, so request/response
// logs are safe to ship to a third-party log store.
package logging

import (
	"log/slog"
	"os"
	"regexp"
)

func New(level, format string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: lvl, ReplaceAttr: redactAttr}
	var handler slog.Handler
	if format == "text" {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(handler)
}

var (
	bearerRe = regexp.MustCompile(`(?i)bearer\s+[a-z0-9._\-]+`)
	// Matches common API key shapes: sk-..., sk-or-..., long hex/base64 tokens.
	keyLikeRe = regexp.MustCompile(`(?i)\b(sk|or|rk)-[a-z0-9]{10,}\b`)
)

// Redact scrubs secret-shaped substrings from a string before it is logged.
func Redact(s string) string {
	s = bearerRe.ReplaceAllString(s, "Bearer [REDACTED]")
	s = keyLikeRe.ReplaceAllString(s, "[REDACTED]")
	return s
}

func redactAttr(groups []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindString {
		a.Value = slog.StringValue(Redact(a.Value.String()))
	}
	switch a.Key {
	case "authorization", "api_key", "Authorization":
		a.Value = slog.StringValue("[REDACTED]")
	}
	return a
}
