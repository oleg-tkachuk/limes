package limes

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/internal/httpx"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
	"github.com/oleg-tkachuk/limes/jwks"
)

// How a protected resource answers a request this module refused: a status,
// a WWW-Authenticate challenge as RFC 6750 §3 (Bearer) and RFC 9449 §7.1
// (DPoP) define it, and an RFC 9457 problem details body. Every service
// built on the module then refuses alike, and a client reads the refusal the
// standards' way rather than one service's.
//
// The descriptions are fixed per kind of refusal: an error's own text can
// name kids, issuers or stores, which is for the server's log, not the
// client.

// headerWWWAuthenticate is the response header a challenge travels in.
const headerWWWAuthenticate = "WWW-Authenticate"

// headerRetryAfter is the response header ErrorResponse.RetryAfter travels
// in, as whole seconds.
const headerRetryAfter = "Retry-After"

// mediaTypeProblem is RFC 9457 §3's media type for problem details.
const mediaTypeProblem = "application/problem+json"

// problemTypeBase prefixes the problem type URIs this module defines: each
// is an anchor of docs/errors.md, which says what the type means, so the URI
// resolves to it (RFC 9457 §3.1.1). problem_types_test.go holds every type
// to an anchor there.
const problemTypeBase = "https://github.com/oleg-tkachuk/limes/blob/main/docs/errors.md#"

// Challenge parameters of RFC 6750 §3 and RFC 9449 §7.1.
const (
	authParamRealm            = "realm"
	authParamError            = "error"
	authParamErrorDescription = "error_description"
	authParamAlgs             = "algs"
)

// Error codes of RFC 6750 §3.1 and RFC 9449 §7.1, §8.
const (
	codeInvalidRequest    = "invalid_request"
	codeInvalidToken      = "invalid_token"
	codeInsufficientScope = "insufficient_scope"
	codeInvalidDPoPProof  = dpop.ErrorCodeInvalidProof
	codeUseDPoPNonce      = dpop.ErrorCodeUseNonce
)

// Problem is an RFC 9457 problem details object.
type Problem struct {
	// Type is a URI naming the kind of problem, after a fixed base
	// (ProblemTypeURI): a refusal's Reason, or for a refusal with none the
	// family it belongs to; for any other error, its Code.
	Type string `json:"type"`
	// Title is a short, fixed summary of the kind.
	Title string `json:"title"`
	// Status repeats the HTTP status.
	Status int `json:"status"`
	// Detail explains this occurrence, in terms safe to show the client:
	// set by ProblemOf, for a code of DetailCodes, as a constant naming the
	// part of the request refused and the rule it broke, never a value.
	Detail string `json:"detail,omitempty"`
	// Reason is the refusal's Reason, an extension member (RFC 9457 §3.2):
	// the stable name a client branches on, which the Type URI ends with.
	// Empty for a refusal with none.
	Reason Reason `json:"reason,omitempty"`
	// Code is the error's Code, an extension member: its Reason, or the
	// narrower code Reason folds into it (docs/errors.md).
	Code Code `json:"code,omitempty"`
	// Category is the Code's Category, an extension member: what the caller
	// does about the error, for a consumer mapping its transport from the
	// problem alone.
	Category Category `json:"category,omitempty"`
	_        noCompare
}

// ErrorResponse is how to answer a refused request.
type ErrorResponse struct {
	// Status is the HTTP status.
	Status int
	// Challenges are the WWW-Authenticate values, one per scheme; none for a
	// refusal that is not about authentication.
	Challenges []string
	// DPoPNonce is the nonce to send in the DPoP-Nonce header, when the
	// refusal asks for one. A use_dpop_nonce challenge always comes with it:
	// when the nonce cannot be given, the refusal is answered as the
	// server's failure instead (RFC 9449 §9).
	DPoPNonce string
	// RetryAfter is how long the client ought to wait before it sends the
	// request again, for the Retry-After header (RFC 9110 §10.2.3): set for
	// a dependency that did not answer and for a full proof quota, and zero
	// for no header otherwise. It is zero for CodeOutcomeUnknown too, whose
	// call may have been applied: only a request the handler makes
	// idempotent may be sent again.
	RetryAfter time.Duration
	// Problem is the body.
	Problem Problem
}

// retryAfter is ErrorResponse.RetryAfter for an outage or a full proof
// quota: long enough that a crowd of clients does not hammer a store coming
// back, short against the tokens' lives. A key set out of reach is not asked
// for again sooner than jwks.DefaultMinRefreshInterval, nor the client.
const retryAfter = 5 * time.Second

// retryAfterOf is how long to wait before a request answered with code is
// sent again, zero to say nothing.
func retryAfterOf(code Code, category Category) time.Duration {
	switch {
	case code == CodeOutcomeUnknown:
		return 0
	case code == CodeKeysUnavailable:
		return jwks.DefaultMinRefreshInterval
	case category == CategoryUnavailable, code == CodeProofQuotaExceeded:
		return retryAfter
	}
	return 0
}

// refusal is how a protected resource answers one kind of refusal.
type refusal struct {
	status int
	code   string // RFC 6750 / RFC 9449 error code; "" for no challenge
	dpop   bool   // the challenge is DPoP's
	bare   bool   // challenge with no error code: the client sent nothing to fault
	slug   string // the problem type, after problemTypeBase, of a refusal with no Reason
	title  string
}

// The answers, one per kind of refusal; refusalRules says which sentinel
// gets which.
var (
	answerKeysUnavailable = refusal{http.StatusServiceUnavailable, "", false, false, "keys-unavailable", "The issuer's keys cannot be fetched"}
	answerMalformed       = refusal{http.StatusBadRequest, codeInvalidRequest, false, false, "malformed-authorization", "The Authorization header is malformed"}
	answerNoCredentials   = refusal{http.StatusUnauthorized, "", false, true, "no-credentials", "Credentials are required"}
	answerNonce           = refusal{http.StatusUnauthorized, codeUseDPoPNonce, true, false, "dpop-nonce-required", "A DPoP proof with the server's nonce is required"}
	answerProof           = refusal{http.StatusUnauthorized, codeInvalidDPoPProof, true, false, "invalid-dpop-proof", "The DPoP proof is missing or invalid"}
	answerToken           = refusal{http.StatusUnauthorized, codeInvalidToken, false, false, "invalid-token", "The access token is invalid"}
	answerScope           = refusal{http.StatusForbidden, codeInsufficientScope, false, false, "insufficient-scope", "The token does not allow this request"}
	answerExhausted       = refusal{http.StatusForbidden, "", false, false, "budget-exhausted", "The token's request or budget limit is exhausted"}
	answerProofQuota      = refusal{http.StatusTooManyRequests, "", false, false, "proof-quota-exceeded", "Too many DPoP proofs inside the replay window"}
	answerConflict        = refusal{http.StatusConflict, "", false, false, "conflict", "The request conflicts with what is on record"}
)

// answerRevocationUnavailable answers a revocation lookup that failed: 503,
// as the issuer's keys out of reach are.
var answerRevocationUnavailable = refusal{http.StatusServiceUnavailable, "", false, false, "revocation-unavailable", "The revocation status cannot be checked"}

// internalError answers any other error: the server's fault, said without
// its text.
var internalError = refusal{status: http.StatusInternalServerError, slug: "internal", title: "The request could not be authorised"}

// ErrorResponse is how to answer a request refused with err, presented
// under scheme. A refusal about the token is challenged under the scheme the
// client used (Bearer when it named none); one about the proof, under DPoP.
// A verifier with DPoP configured also advertises its algorithms in a DPoP
// challenge, and hands out a fresh nonce with use_dpop_nonce; when it cannot
// give one, it logs why (VerifierConfig.Logger) and answers the server's
// failure for a challenge without a nonce is one the client cannot satisfy.
// A dependency's failure, CategoryUnavailable, is answered with the problem
// ProblemOf gives it: 503 for ErrStoreUnavailable, 504 for ErrStoreTimeout.
// Any other error it has no answer for — ErrInvalidRequest's family but
// ErrMalformedAuthorization, ErrNotFound, a store's failure that names no
// code — is answered 500, without its text.
func (v *Verifier) ErrorResponse(ctx context.Context, err error, scheme AuthScheme) ErrorResponse {
	// The refusal of err's code answers it, or the first err matches
	// (refusalOf); none, the server's fault.
	rule, ok := refusalOf(err)
	if !ok {
		return serverAnswer(err)
	}
	r, kind := rule.answer, rule.answer.slug
	if rule.reason != "" {
		kind = string(rule.reason)
	}
	resp := answer(r, kind, rule.reason)
	resp.Problem.Code, _ = CodeOf(err)
	resp.Problem.Category, _ = CategoryOf(err)
	// A code with a status of its own, the refusal's, is answered with its
	// own problem, as ProblemOf answers it: a meter conflict is typed by
	// its code, not as the family's conflict.
	if cr, ok := codeRuleFor(err); ok && cr.status == r.status {
		resp.Problem = problemOfRule(cr)
	}
	resp.RetryAfter = retryAfterOf(resp.Problem.Code, resp.Problem.Category)
	if r.code == "" && !r.bare {
		return resp
	}
	dpopConfigured := v.cfg.DPoP != nil
	challengeDPoP := r.dpop || scheme == AuthSchemeDPoP
	if challengeDPoP {
		resp.Challenges = append(resp.Challenges, challenge(AuthSchemeDPoP, v.cfg.Realm, r.code, r.title, dpopConfigured))
	} else {
		resp.Challenges = append(resp.Challenges, challenge(AuthSchemeBearer, v.cfg.Realm, r.code, r.title, false))
		if dpopConfigured {
			resp.Challenges = append(resp.Challenges, challenge(AuthSchemeDPoP, v.cfg.Realm, "", "", true))
		}
	}
	if r.code == codeUseDPoPNonce {
		nonce, nerr := v.DPoPNonce(ctx)
		if nerr != nil {
			v.logger().ErrorContext(ctx, "limes: no DPoP nonce for a use_dpop_nonce challenge; answering the server's failure",
				logsafe.Error(logKeyError, nerr), slog.String(logKeyReason, string(rule.reason)))
			return serverAnswer(nerr)
		}
		resp.DPoPNonce = nonce
	}
	return resp
}

// answer is the response r gives, its problem typed kind, with reason.
func answer(r refusal, kind string, reason Reason) ErrorResponse {
	return ErrorResponse{
		Status:  r.status,
		Problem: Problem{Type: problemTypeBase + kind, Title: r.title, Status: r.status, Reason: reason},
	}
}

// serverAnswer is the answer to err, no refusal: a dependency's failure as
// its code's problem, to retry, and any other as internalAnswer.
func serverAnswer(err error) ErrorResponse {
	r, ok := codeRuleFor(err)
	if !ok || r.category != CategoryUnavailable || r.status == 0 {
		return internalAnswer()
	}
	return ErrorResponse{Status: r.status, RetryAfter: retryAfterOf(r.code, r.category), Problem: problemOfRule(r)}
}

// internalAnswer is the server's failure, 500, with no challenge: its
// problem carries CodeInternal and CategoryInternal, as ProblemFor's does.
func internalAnswer() ErrorResponse {
	resp := answer(internalError, internalError.slug, "")
	resp.Problem.Code, resp.Problem.Category = CodeInternal, CategoryInternal
	return resp
}

// logger is VerifierConfig.Logger, or slog.Default() for none.
func (v *Verifier) logger() *slog.Logger { return orDefault(v.cfg.Logger) }

// challenge is one WWW-Authenticate challenge (RFC 9110 §11.6.1): the scheme,
// then error and error_description (RFC 6750 §3) when there is an error, for
// DPoP the accepted algorithms (RFC 9449 §7.1), and the realm. The realm is
// what keeps a challenge with no error code valid: RFC 6750 §3 requires at
// least one auth-param after the scheme.
func challenge(scheme AuthScheme, realm, code, description string, withAlgs bool) string {
	var params []string
	if code != "" {
		params = append(params, authParam(authParamError, code), authParam(authParamErrorDescription, description))
	}
	if withAlgs {
		params = append(params, authParam(authParamAlgs, strings.Join(dpop.SigningAlgorithms(), " ")))
	}
	params = append(params, authParam(authParamRealm, realm))
	return string(scheme) + " " + strings.Join(params, ", ")
}

// authParam is name="value" as a quoted-string (RFC 9110 §5.6.4), with only
// the characters RFC 6750 §3 allows in a value.
func authParam(name, value string) string {
	clean := strings.Map(func(r rune) rune {
		if authParamChar(r) {
			return r
		}
		return -1
	}, value)
	return name + `="` + clean + `"`
}

// authParamChar reports whether RFC 6750 §3 allows r in an auth-param value:
// %x20-21 / %x23-5B / %x5D-7E.
func authParamChar(r rune) bool {
	return r == 0x20 || r == 0x21 || r >= 0x23 && r <= 0x5B || r >= 0x5D && r <= 0x7E
}

// delaySeconds is d as the delay-seconds of a Retry-After, rounded up.
func delaySeconds(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}

// WriteErrorResponse writes resp: its status, challenges, nonce, Retry-After
// and problem.
func WriteErrorResponse(w http.ResponseWriter, resp ErrorResponse) {
	h := w.Header()
	for _, c := range resp.Challenges {
		h.Add(headerWWWAuthenticate, c)
	}
	if resp.DPoPNonce != "" {
		h.Set(dpop.NonceHeader, resp.DPoPNonce)
	}
	if resp.RetryAfter > 0 {
		h.Set(headerRetryAfter, delaySeconds(resp.RetryAfter))
	}
	body, err := json.Marshal(resp.Problem)
	if err != nil {
		http.Error(w, http.StatusText(resp.Status), resp.Status)
		return
	}
	h.Set(httpx.HeaderContentType, mediaTypeProblem)
	h.Set(httpx.HeaderContentLength, strconv.Itoa(len(body)))
	// No store: a refusal is about this request's credentials.
	h.Set(httpx.HeaderCacheControl, httpx.DirectiveNoStore)
	w.WriteHeader(resp.Status)
	_, _ = w.Write(body)
}
