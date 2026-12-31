package exchange

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
)

// records is a slog.Handler keeping what it is given.
type records struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (r *records) Enabled(context.Context, slog.Level) bool { return true }
func (r *records) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recs = append(r.recs, rec)
	return nil
}
func (r *records) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *records) WithGroup(string) slog.Handler      { return r }

// last is the level and message of the last record.
func (r *records) last() (slog.Level, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.recs) == 0 {
		return 0, ""
	}
	rec := r.recs[len(r.recs)-1]
	return rec.Level, rec.Message
}

// lastWraps reports whether the last record's error attribute is or wraps
// target.
func (r *records) lastWraps(target error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.recs) == 0 {
		return false
	}
	found := false
	r.recs[len(r.recs)-1].Attrs(func(a slog.Attr) bool {
		err, ok := a.Value.Any().(error)
		found = found || ok && errors.Is(err, target)
		return true
	})
	return found
}

// Every exchange is logged: a grant at INFO, a refusal at WARN, the
// server's failure at ERROR.
func TestExchangeLogsEveryOutcome(t *testing.T) {
	f := newFixture(t, fixtureConfig{})
	logs := &records{}
	f.ex.cfg.Logger = slog.New(logs)
	token := f.idp.sign(t, typeAccessToken, accessClaims())
	failing := func(context.Context, Grant) (Decision, error) {
		return Decision{}, errors.New("down")
	}
	for name, tc := range map[string]struct {
		policy Policy
		req    Request
		level  slog.Level
		msg    string
	}{
		"a grant":   {f.readPolicy, request(token), slog.LevelInfo, "exchange granted"},
		"a refusal": {f.readPolicy, request("a.b.c"), slog.LevelWarn, "exchange refused"},
		"a failure": {failing, request(token), slog.LevelError, "exchange refused"},
	} {
		f.ex.cfg.Policy = tc.policy
		_, _ = f.ex.Exchange(t.Context(), tc.req)
		if level, msg := logs.last(); level != tc.level || msg != tc.msg {
			t.Errorf("%s logged %s %q, want %s %q", name, level, msg, tc.level, tc.msg)
		}
	}
}

// rawLines is a handler that escapes nothing: a host's own can be one.
type rawLines struct {
	buf   *strings.Builder
	attrs []slog.Attr
}

func (h rawLines) Enabled(context.Context, slog.Level) bool { return true }
func (h rawLines) Handle(_ context.Context, rec slog.Record) error {
	h.buf.WriteString(rec.Message)
	write := func(a slog.Attr) bool {
		fmt.Fprintf(h.buf, " %s=%v", a.Key, a.Value.Any())
		return true
	}
	for _, a := range h.attrs {
		write(a)
	}
	rec.Attrs(write)
	h.buf.WriteByte('\n')
	return nil
}
func (h rawLines) WithAttrs(attrs []slog.Attr) slog.Handler {
	return rawLines{buf: h.buf, attrs: append(slices.Clone(h.attrs), attrs...)}
}
func (h rawLines) WithGroup(string) slog.Handler { return h }

// forged is text that adds a log line under a handler that escapes nothing.
const forged = "x\r\nlevel=ERROR"

// forgingSubjects answers every token with the subject and error it holds.
type forgingSubjects struct {
	subject Subject
	err     error
}

func (s forgingSubjects) VerifySubject(context.Context, string) (Subject, error) {
	return s.subject, s.err
}

// Neither the subject a token names nor the text of a verifier's error can
// break the line a refused exchange logs in two.
func TestRefusedExchangeLogsOneLine(t *testing.T) {
	for name, subjects := range map[string]forgingSubjects{
		"subject": {subject: Subject{Issuer: forged, Subject: forged}},
		"error":   {err: errors.New(forged)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, fixtureConfig{})
			var buf strings.Builder
			f.ex.cfg.Subjects, f.ex.cfg.Logger = subjects, slog.New(rawLines{buf: &buf})
			if _, err := f.ex.Exchange(t.Context(), request("token")); err == nil {
				t.Fatal("exchanged")
			}
			line, found := strings.CutSuffix(buf.String(), "\n")
			if !found || strings.ContainsAny(line, "\r\n") || !strings.Contains(line, `x\r\nlevel=ERROR`) {
				t.Errorf("logged %q, want one line with the break escaped", buf.String())
			}
		})
	}
}
