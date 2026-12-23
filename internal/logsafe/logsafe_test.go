package logsafe

import (
	"errors"
	"testing"
)

func TestString(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain text", "limes:k1", "limes:k1"},
		{"line feed", "k1\nlevel=ERROR", `k1\nlevel=ERROR`},
		{"carriage return", "k1\rlevel=ERROR", `k1\rlevel=ERROR`},
		{"both", "k1\r\nk2", `k1\r\nk2`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := String("kid", tc.in)
			if got.Key != "kid" || got.Value.String() != tc.want {
				t.Errorf("String = %v, want kid=%s", got, tc.want)
			}
		})
	}
}

type codedError struct{ text string }

func (e codedError) Error() string { return e.text }

func TestErrorKeepsTheChain(t *testing.T) {
	base := codedError{"refused\nlevel=ERROR"}
	got, ok := Error("error", base).Value.Any().(error)
	if !ok {
		t.Fatal("the attribute's value is not an error")
	}
	if want := `refused\nlevel=ERROR`; got.Error() != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if !errors.Is(got, base) {
		t.Error("the logged error no longer matches the original")
	}
	if as, ok := errors.AsType[codedError](got); !ok || as != base {
		t.Errorf("AsType = %v, %v, want the original", as, ok)
	}
}
