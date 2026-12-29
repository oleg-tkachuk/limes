package exchange

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
)

// exchangeSentinels are the package's exported sentinels, by name.
var exchangeSentinels = map[string]error{
	"ErrInvalidRequest": ErrInvalidRequest, "ErrInvalidClient": ErrInvalidClient,
	"ErrUnauthorizedClient": ErrUnauthorizedClient, "ErrServerError": ErrServerError, "ErrTemporarilyUnavailable": ErrTemporarilyUnavailable,
	"ErrInvalidGrant": ErrInvalidGrant, "ErrInvalidTarget": ErrInvalidTarget,
	"ErrInvalidScope": ErrInvalidScope, "ErrInvalidAuthorizationDetails": ErrInvalidAuthorizationDetails,
	"ErrUnsupportedGrantType": ErrUnsupportedGrantType, "ErrTargetExchanged": ErrTargetExchanged,
}

// declaredSentinels are the exported Err variables this package's non-test
// files declare.
func declaredSentinels(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.VAR {
				for _, spec := range gen.Specs {
					for _, n := range spec.(*ast.ValueSpec).Names {
						if strings.HasPrefix(n.Name, "Err") && n.IsExported() {
							names = append(names, n.Name)
						}
					}
				}
			}
		}
	}
	sort.Strings(names)
	return names
}

// Every sentinel of the exchange, and every proof refusal it passes on, is
// answered with an RFC 6749 §5.2 error of its own rule.
func TestEverySentinelHasAnError(t *testing.T) {
	var listed []string
	for name := range exchangeSentinels {
		listed = append(listed, name)
	}
	sort.Strings(listed)
	if declared := declaredSentinels(t); !slices.Equal(declared, listed) {
		t.Fatalf("the sources declare %q; the test lists %q", declared, listed)
	}
	all := merged(exchangeSentinels, map[string]error{
		"dpop.ErrNonceRequired": dpop.ErrNonceRequired, "dpop.ErrRequired": dpop.ErrRequired,
		"dpop.ErrInvalid": dpop.ErrInvalid, "dpop.ErrReplayed": dpop.ErrReplayed,
		"dpop.ErrReplayQuota": dpop.ErrReplayQuota,
	})
	for name, err := range all {
		got, ok := ErrorOf(fmt.Errorf("context: %w", err))
		if !ok || got.Code == "" || got.Status == 0 || got.Description == "" {
			t.Errorf("%s: ErrorOf = %+v, %v; want a code, a status and a description", name, got, ok)
		}
	}
	if len(refusals) != len(all) {
		t.Errorf("%d rules for %d sentinels", len(refusals), len(all))
	}
}

// merged is a and b in one map.
func merged(a, b map[string]error) map[string]error {
	out := map[string]error{}
	maps.Copy(out, a)
	maps.Copy(out, b)
	return out
}

func TestErrorOf(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"a refused subject token":   {ErrInvalidGrant, http.StatusBadRequest, codeInvalidGrant},
		"another target":            {fmt.Errorf("x: %w", ErrInvalidTarget), http.StatusBadRequest, codeInvalidTarget},
		"a token exchanged already": {fmt.Errorf("x: %w", ErrTargetExchanged), http.StatusBadRequest, codeInvalidTarget},
		"a client unknown":          {ErrInvalidClient, http.StatusUnauthorized, codeInvalidClient},
		"a nonce required":          {dpop.ErrNonceRequired, http.StatusBadRequest, codeUseDPoPNonce},
		"a client past its share":   {fmt.Errorf("x: %w", dpop.ErrReplayQuota), http.StatusTooManyRequests, codeTemporarilyUnavailable},
		"the server failing":        {ErrServerError, http.StatusInternalServerError, codeServerError},
	} {
		if got, ok := ErrorOf(tc.err); !ok || got.Status != tc.status || got.Code != tc.code {
			t.Errorf("%s: ErrorOf = %+v, %v; want %d %s", name, got, ok, tc.status, tc.code)
		}
	}
	if got, ok := ErrorOf(errors.New("a store's own")); ok {
		t.Errorf("ErrorOf of an error not the exchange's = %+v", got)
	}
	if codes := ErrorCodes(); !slices.Contains(codes, codeInvalidGrant) || slices.Contains(codes, "") {
		t.Errorf("ErrorCodes = %q", codes)
	}
}

// docRow reads a row of docs/errors.md's tables: its code and HTTP status.
var docRow = regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| ([0-9]{3}) \\|")

// docs/errors.md lists every error the exchange answers with, with its
// status.
func TestErrorsDocListsEveryExchangeError(t *testing.T) {
	raw, err := os.ReadFile("../docs/errors.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(raw)
	if i := strings.Index(section, exchangeSection); i >= 0 {
		section = section[i:]
	} else {
		t.Fatalf("docs/errors.md has no %q section", exchangeSection)
	}
	doc := map[string][]string{}
	for _, m := range docRow.FindAllStringSubmatch(section, -1) {
		doc[m[1]] = append(doc[m[1]], m[2])
	}
	for _, rule := range refusals {
		if got := doc[rule.code]; !slices.Contains(got, strconv.Itoa(rule.status)) {
			t.Errorf("docs/errors.md lists %q with status %q; ErrorOf answers %d", rule.code, got, rule.status)
		}
	}
}

// exchangeSection heads the exchange's table in docs/errors.md.
const exchangeSection = "## The exchange's codes"

// Every sentinel of the exchange has a code of limes's own, which limes's
// functions answer — through a wrap, and ahead of a limes error it wraps —
// with the status and code ErrorOf answers, so one mapping of limes's
// categories covers the exchange.
func TestLimesKnowsEveryExchangeCode(t *testing.T) {
	codes := limes.Codes()
	for name, err := range exchangeSentinels {
		wrapped := fmt.Errorf("exchanging: %w: %w", err, limes.ErrRevoked)
		want, _ := ErrorOf(err)
		if got, ok := limes.CodeOf(wrapped); !ok || string(got) != want.Code {
			t.Errorf("limes.CodeOf(%s) = %q, %v; want %q, as ErrorOf answers", name, got, ok, want.Code)
		}
		category, ok := limes.CategoryOf(wrapped)
		if !ok || !slices.Contains(limes.Categories(), category) {
			t.Errorf("limes.CategoryOf(%s) = %q, %v; want one of limes.Categories()", name, category, ok)
		}
		p, ok := limes.ProblemOf(wrapped)
		if !ok || string(p.Code) != want.Code || p.Category != category || p.Status != want.Status || p.Title == "" {
			t.Errorf("limes.ProblemOf(%s) = %+v, %v; want code %q, category %q, status %d", name, p, ok, want.Code, category, want.Status)
		}
		if got, ok := limes.ProblemOfCode(p.Code); !ok || !reflect.DeepEqual(got, p) {
			t.Errorf("limes.ProblemOfCode(%q) = %+v, %v; want %+v, as ProblemOf answers", p.Code, got, ok, p)
		}
		if !slices.Contains(codes, limes.Code(want.Code)) {
			t.Errorf("limes.Codes() lacks %q", want.Code)
		}
	}
}

// docCategory reads a row of docs/errors.md's code tables: its code and, in
// the last column, its category.
var docCategory = regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| [0-9]{3} \\| .* \\| `([a-z_]+)` \\|$")

// docs/errors.md lists every error the exchange answers with in the
// category limes answers it in.
func TestErrorsDocListsEveryExchangeCategory(t *testing.T) {
	raw, err := os.ReadFile("../docs/errors.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(raw)
	if i := strings.Index(section, exchangeSection); i >= 0 {
		section = section[i:]
	} else {
		t.Fatalf("docs/errors.md has no %q section", exchangeSection)
	}
	doc := map[string]string{}
	for _, m := range docCategory.FindAllStringSubmatch(section, -1) {
		doc[m[1]] = m[2]
	}
	for _, rule := range refusals {
		// A client past its share of the replay cache is answered with a code
		// that is limes's for another error; the error has its own.
		code, _ := limes.CodeOf(rule.err)
		if _, coded := limes.ProblemOfCode(limes.Code(rule.code)); coded && string(code) != rule.code {
			continue
		}
		_, coded := limes.ProblemOfCode(limes.Code(rule.code))
		want, _ := limes.CategoryOf(rule.err)
		switch got, listed := doc[rule.code]; {
		case coded && got != string(want):
			t.Errorf("docs/errors.md lists %q in category %q; limes.CategoryOf says %q", rule.code, got, want)
		case !coded && listed:
			t.Errorf("docs/errors.md lists %q, no limes.Code, in category %q: it would join limes's contract", rule.code, got)
		}
	}
}

// Every error ErrorOf answers, the proof refusals among them, has a limes
// code and a category, so a consumer maps an exchange's errors by
// limes.ProblemOf alone, and reads ErrorOf only for the RFC 6749 body.
func TestEveryErrorOfHasALimesCategory(t *testing.T) {
	for _, rule := range refusals {
		wrapped := fmt.Errorf("exchanging: %w", rule.err)
		p, ok := limes.ProblemOf(wrapped)
		if !ok || p.Code == "" || !slices.Contains(limes.Categories(), p.Category) || !slices.Contains(limes.Codes(), p.Code) {
			t.Errorf("%s (%v): limes.ProblemOf = %+v, %v; want a code of limes.Codes() and a category", rule.code, rule.err, p, ok)
		}
	}
}
