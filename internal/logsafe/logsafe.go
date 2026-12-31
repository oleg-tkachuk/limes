// Package logsafe makes log attributes of text a request or a token
// chose. slog's own handlers escape a line break; a host's handler may not,
// and the text could then forge a log line.
package logsafe

import (
	"log/slog"
	"strings"
)

var lineBreaks = strings.NewReplacer("\n", `\n`, "\r", `\r`)

// String is value under key, its line breaks escaped.
func String(key, value string) slog.Attr {
	return slog.String(key, lineBreaks.Replace(value))
}

// Error is err under key, its text's line breaks escaped. The value is still
// an error, and matches what err matches.
func Error(key string, err error) slog.Attr {
	return slog.Any(key, &escaped{err: err}) //nolint:forbidigo // its text is escaped
}

// escaped is an error whose text is on one line.
type escaped struct{ err error }

func (e *escaped) Error() string { return lineBreaks.Replace(e.err.Error()) }

// Unwrap is the error whose text is escaped.
func (e *escaped) Unwrap() error { return e.err }
