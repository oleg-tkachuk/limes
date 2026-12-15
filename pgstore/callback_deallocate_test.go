package pgstore

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/oleg-tkachuk/limes/meter"
)

// callsAfterDeallocate is how many store calls follow one whose callback
// deallocated the connection's statements: enough to reach every pooled
// connection more than once.
const callsAfterDeallocate = 2 * appPoolConns

// lostStatementLine is the line a call that met a statement its connection
// no longer has logs.
const lostStatementLine = "statement prepared on the call's connection was gone"

// A callback that deallocates the statements prepared on its connection
// costs the pool at most the one call that meets a statement gone: that
// call has its connection's statements prepared afresh, and says so, so
// the calls after it on the connection do not fail the same way.
func TestACallbackDeallocatingStatementsCostsAtMostOneCall(t *testing.T) {
	for _, c := range callbackCalls {
		t.Run(c.name, func(t *testing.T) {
			app.Reset() // no connection an earlier case left behind
			f := newTenantFixture(t)
			var logged bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logged, nil))
			var err error
			if f.records, err = NewStore(Config{DB: app, Now: f.clock.Now, Logger: logger}); err != nil {
				t.Fatal(err)
			}
			if f.usage, err = NewUsageStore(Config{DB: app, Now: f.clock.Now, Logger: logger}); err != nil {
				t.Fatal(err)
			}
			ctx := WithTenant(t.Context(), f.mine)
			failed := 0
			if err := c.run(t, f, ctx, func(ctx context.Context) error {
				return execEach(ctx, sqlDeallocateAll)
			}); isLostStatement(err) {
				failed++
			}
			subject := meterSubject(f.child.ID, f.mine)
			for i := range callsAfterDeallocate {
				_, err := f.usage.Charge(ctx, meter.ChargeRequest{Subject: subject, Amount: 1}, nil)
				switch {
				case err == nil:
				case isLostStatement(err):
					failed++
				default:
					t.Fatalf("charge %d after %s whose callback deallocated the statements: %v", i+1, c.name, err)
				}
			}
			if failed > 1 {
				t.Errorf("%d calls after %s whose callback deallocated the statements failed on one gone, want at most 1", failed, c.name)
			}
			if failed == 1 && !strings.Contains(logged.String(), lostStatementLine) {
				t.Errorf("a call met a statement gone and logged %s, want %q", logged.String(), lostStatementLine)
			}
		})
	}
}
