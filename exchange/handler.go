package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
)

// The token request's parameters and values (RFC 8693 §2.1, RFC 8707 §2,
// RFC 9396 §2, RFC 6749 §3.3).
const (
	GrantTypeTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange" //nolint:gosec // G101: a grant type URI, not a credential
	// The subject token types a JWT access token arrives as.
	TokenTypeAccessToken = "urn:ietf:params:oauth:token-type:access_token" //nolint:gosec // G101: a token type URI, not a credential
	TokenTypeJWT         = "urn:ietf:params:oauth:token-type:jwt"          //nolint:gosec // G101: a token type URI, not a credential

	paramGrantType            = "grant_type"
	paramSubjectToken         = "subject_token"
	paramSubjectTokenType     = "subject_token_type"
	paramActorToken           = "actor_token"
	paramActorTokenType       = "actor_token_type"
	paramRequestedTokenType   = "requested_token_type"
	paramResource             = "resource"
	paramAudience             = "audience"
	paramScope                = "scope"
	paramAuthorizationDetails = "authorization_details"

	// formContentType is the token request's media type (RFC 6749 §3.2).
	formContentType = "application/x-www-form-urlencoded"
	jsonContentType = "application/json"
	headerDPoP      = "DPoP"
	headerDPoPNonce = "DPoP-Nonce"
	// headerAuthorization carries the client's credentials when it
	// authenticates by an HTTP scheme, and headerWWWAuthenticate the
	// challenge refusing them (RFC 6749 §5.2).
	headerAuthorization   = "Authorization"
	headerWWWAuthenticate = "WWW-Authenticate"
	// tokenSymbols are the characters besides letters and digits an RFC 9110
	// §5.6.2 token may hold, as an authentication scheme is.
	tokenSymbols = "!#$%&'*+-.^_`|~" //nolint:gosec // G101: the RFC 9110 tchar set, not a credential
	// schemeEnd ends an Authorization header's scheme (RFC 9110 §11.4).
	schemeEnd = " \t"
	// cacheNoStore keeps a token response out of every cache (RFC 6749 §5.1).
	cacheNoStore = "no-store"
	// pragmaNoCache is the Pragma a token response carries beside
	// cacheNoStore, for HTTP/1.0 caches (RFC 6749 §5.1).
	pragmaNoCache = "no-cache"
)

// repeatable are the parameters a request may send more than once (RFC
// 8693 §2.1, RFC 8707 §2); RFC 6749 §3.2 forbids repeating any other.
var repeatable = map[string]bool{paramResource: true, paramAudience: true}

// DefaultMaxBodyBytes bounds a token request's body when the config names
// no MaxBodyBytes: a subject token, a proof and the parameters fit in a few
// kilobytes.
const DefaultMaxBodyBytes = 64 << 10

// The RFC 6749 §5.2 error codes, with RFC 8707's, RFC 9396 §5's and RFC
// 9449's: limes's codes of the same names, and dpop's for a proof, which
// limes answers by its own proof codes.
const (
	codeInvalidRequest              = string(limes.CodeInvalidRequest)
	codeInvalidClient               = string(limes.CodeInvalidClient)
	codeUnauthorizedClient          = string(limes.CodeUnauthorizedClient)
	codeInvalidGrant                = string(limes.CodeInvalidGrant)
	codeInvalidTarget               = string(limes.CodeInvalidTarget)
	codeInvalidScope                = string(limes.CodeInvalidScope)
	codeInvalidAuthorizationDetails = string(limes.CodeInvalidAuthorizationDetails)
	codeUnsupportedGrantType        = string(limes.CodeUnsupportedGrantType)
	codeInvalidDPoPProof            = dpop.ErrorCodeInvalidProof
	codeUseDPoPNonce                = dpop.ErrorCodeUseNonce
	codeServerError                 = string(limes.CodeServerError)
	// codeTemporarilyUnavailable answers a client past its share of the
	// replay cache, with 429: RFC 9449 names no code for it. The code is RFC
	// 6749 §4.1.2.1's, defined for the authorization endpoint and borrowed
	// here for a refusal that lifts by itself; RFC 8628's slow_down, the one
	// token endpoint code about rate, means a device flow's polling.
	codeTemporarilyUnavailable = "temporarily_unavailable"
)

// HandlerConfig configures a Handler.
type HandlerConfig struct {
	// Exchanger exchanges the tokens. Required.
	Exchanger *Exchanger
	// Authenticate authenticates the client making the request — by mTLS,
	// a client assertion, a shared secret — and names the audiences its
	// subject tokens may be issued for. An error that is or wraps
	// ErrUnauthorizedClient refuses an authenticated client that may not
	// exchange: 400 unauthorized_client. One that is or wraps ErrServerError
	// is the server's failure: 500 server_error, or, when it wraps a
	// dependency's outage (ErrTemporarilyUnavailable), 503
	// temporarily_unavailable, the error logged at ERROR
	// and kept out of the body, so name the client in it. One that wraps
	// dpop.ErrReplayQuota is a client past its share of a replay cache, as
	// exchange/clientauth returns: 429 temporarily_unavailable. Any other error
	// refuses the client as not authenticated, ErrInvalidClient:
	// invalid_client, 401 with a challenge in the scheme of its
	// Authorization header, or 400 when it sent none (mTLS, a client
	// assertion). Required.
	Authenticate func(r *http.Request) (Client, error)
	// EndpointURL is the token endpoint's URL as clients call it, which
	// their DPoP proofs name (htu). Required when the Exchanger checks DPoP
	// or narrows capabilities (Config.DPoP or Config.Capabilities).
	EndpointURL string
	// MaxBodyBytes bounds the request body the Handler reads. Zero:
	// DefaultMaxBodyBytes; negative is refused. A request whose form the caller parsed already —
	// one /token path serving several grants — is read from r.PostForm, its
	// body left unread, so the caller's own bound is the one that applies;
	// the Handler still checks its content type, and drops empty values
	// from r.PostForm in place.
	MaxBodyBytes int64
	// Logger logs refusals of malformed requests; the Exchanger logs the
	// rest. Nil: slog.Default().
	Logger *slog.Logger
}

// Handler is an RFC 8693 token endpoint over an Exchanger, for a gateway or
// a token service shared within one trust domain.
type Handler struct {
	cfg HandlerConfig
}

// NewHandler builds a Handler, refusing with limes.ErrInvalidConfig a config
// without an exchanger or a client authenticator, one whose Exchanger checks
// DPoP or narrows capabilities with no endpoint URL, or a negative
// MaxBodyBytes.
func NewHandler(cfg HandlerConfig) (*Handler, error) {
	switch {
	case cfg.Exchanger == nil:
		return nil, fmt.Errorf("%w: exchange: HandlerConfig.Exchanger required", limes.ErrInvalidConfig)
	case cfg.Authenticate == nil:
		return nil, fmt.Errorf("%w: exchange: HandlerConfig.Authenticate required", limes.ErrInvalidConfig)
	case (cfg.Exchanger.cfg.DPoP != nil || cfg.Exchanger.cfg.Capabilities != nil) && cfg.EndpointURL == "":
		// A bound capability is narrowed with a proof over it, which its
		// verifier checks against this URL.
		return nil, fmt.Errorf("%w: exchange: HandlerConfig.EndpointURL required to check DPoP proofs", limes.ErrInvalidConfig)
	case cfg.MaxBodyBytes < 0:
		return nil, fmt.Errorf("%w: exchange: HandlerConfig.MaxBodyBytes is negative", limes.ErrInvalidConfig)
	}
	if cfg.MaxBodyBytes == 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Handler{cfg: cfg}, nil
}

// tokenResponse is a successful response (RFC 8693 §2.2.1). Scope and
// AuthorizationDetails state what was granted, when the request asked for
// either: the scopes the policy granted (Result.Scopes), which RFC 6749
// §5.1 requires where they differ from those asked, and the capability's
// caveats as one entry of
// AuthorizationDetailsTypeCaveats (RFC 9396 §7), as introspection states
// them.
type tokenResponse struct {
	AccessToken          string            `json:"access_token"`
	IssuedTokenType      string            `json:"issued_token_type"`
	TokenType            string            `json:"token_type"`
	ExpiresIn            int64             `json:"expires_in"`
	Scope                string            `json:"scope,omitempty"`
	AuthorizationDetails []json.RawMessage `json:"authorization_details,omitempty"`
}

// errorResponse is a refusal (RFC 6749 §5.2). The description is fixed per
// code: an error's own text, which can name subjects and clients, stays in
// the log.
type errorResponse = Error

// Error is the RFC 6749 §5.2 error response an exchange refused with: what
// the token endpoint answers, for an in-process Exchanger to answer alike
// (ErrorOf, docs/errors.md).
type Error struct {
	// Status is the HTTP status. An invalid_client the endpoint answers
	// 401 with a challenge in the client's scheme, and 400 when the client
	// named none (RFC 9110 §15.5.2).
	Status int `json:"-"`
	// Code is the error code: RFC 6749 §5.2's, RFC 8707's invalid_target,
	// RFC 9396's invalid_authorization_details, RFC 9449's DPoP codes, or
	// temporarily_unavailable (RFC 6749 §4.1.2.1): 429 for a client past
	// its share of the DPoP replay cache, 503 for a dependency that did not
	// answer.
	Code string `json:"error"`
	// Description is a fixed, client-safe sentence; never the error's text.
	Description string `json:"error_description,omitempty"`
	// RetryAfter is how long the client ought to wait before it asks again,
	// sent as the Retry-After header (RFC 9110 §10.2.3): with a 503, and
	// with the 429 of a client past its share of the replay cache. Zero:
	// no header, as for a store that lost the answer to a commit
	// (limes.ErrOutcomeUnknown), whose write may have been applied.
	RetryAfter time.Duration `json:"-"`
}

// headerRetryAfter is the header Error.RetryAfter travels in, as whole
// seconds.
const headerRetryAfter = "Retry-After"

// retryAfter is Error.RetryAfter for an outage or a full share of the replay
// cache, limes.ErrorResponse's for them.
const retryAfter = 5 * time.Second

// serverErrorOf is err, an ErrServerError holding an outage as the
// ErrTemporarilyUnavailable it is answered as.
func serverErrorOf(err error) error {
	if errors.Is(err, ErrServerError) {
		return serverError(err)
	}
	return err
}

// ErrorOf is the error response err, an exchange's refusal or failure, is
// answered with, and false for an error that is none of the exchange's —
// which the endpoint answers as server_error, 500. An ErrServerError
// with a dependency's failure in its chain (limes.CategoryUnavailable) is
// answered as ErrTemporarilyUnavailable, with no RetryAfter when the outage
// is limes.ErrOutcomeUnknown, as limes.ErrorResponse has none. A use_dpop_nonce answer
// carries a fresh nonce in the DPoP-Nonce header (RFC 9449 §8).
func ErrorOf(err error) (Error, bool) {
	err = serverErrorOf(err)
	for _, rule := range refusals {
		if errors.Is(err, rule.err) {
			answer := Error{Status: rule.status, Code: rule.code, Description: rule.description}
			if rule.code == codeTemporarilyUnavailable && !errors.Is(err, limes.ErrOutcomeUnknown) {
				answer.RetryAfter = retryAfter
			}
			return answer, true
		}
	}
	return Error{}, false
}

// ErrorCodes is every error code ErrorOf answers with, in a fixed order.
func ErrorCodes() []string {
	var out []string
	for _, rule := range refusals {
		if !slices.Contains(out, rule.code) {
			out = append(out, rule.code)
		}
	}
	return out
}

// ServeHTTP answers a token exchange request.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	req, subjectType, err := h.readRequest(w, r)
	if err != nil {
		logRefusal(r, h.cfg.Logger, "exchange", err)
		h.refuse(w, r, err)
		return
	}
	var res Result
	if subjectType == IssuedTokenTypeCapability {
		res, err = h.cfg.Exchanger.Narrow(r.Context(), NarrowRequest(req))
	} else {
		res, err = h.cfg.Exchanger.Exchange(r.Context(), req)
	}
	if err != nil {
		h.refuse(w, r, err)
		return
	}
	resp, err := h.response(req, res)
	if err != nil {
		h.cfg.Logger.ErrorContext(r.Context(), "exchange: encode granted caveats", slog.String("capability", res.Capability.ID.String()), logsafe.Error("error", err))
		h.write(w, http.StatusInternalServerError, errorResponse{Code: codeServerError})
		return
	}
	h.write(w, http.StatusOK, resp)
}

// response is the answer granting res for req.
func (h *Handler) response(req Request, res Result) (tokenResponse, error) {
	resp := tokenResponse{
		AccessToken: res.Token, IssuedTokenType: IssuedTokenTypeCapability, TokenType: res.TokenType,
		ExpiresIn: int64(res.Capability.ExpiresAt.Sub(h.cfg.Exchanger.cfg.Now()).Round(time.Second) / time.Second),
		Scope:     strings.Join(res.Scopes, " "),
	}
	if len(req.AuthorizationDetails) > 0 {
		detail, err := caveatsDetail(res.Capability.Caveats)
		if err != nil {
			return tokenResponse{}, err
		}
		resp.AuthorizationDetails = []json.RawMessage{detail}
	}
	return resp, nil
}

// readRequest reads and authenticates a token exchange request, and names
// the type of its subject token.
func (h *Handler) readRequest(w http.ResponseWriter, r *http.Request) (Request, string, error) {
	form, err := readForm(w, r, h.cfg.MaxBodyBytes)
	if err != nil {
		return Request{}, "", err
	}
	if err := checkForm(form); err != nil {
		return Request{}, "", err
	}
	client, err := authenticate(h.cfg.Authenticate, r)
	if err != nil {
		return Request{}, "", err
	}
	proof, err := h.proofOf(r)
	if err != nil {
		return Request{}, "", err
	}
	scopes, err := parseScope(form.Get(paramScope))
	if err != nil {
		return Request{}, "", err
	}
	req := Request{
		Client: client, SubjectToken: form.Get(paramSubjectToken),
		Resources: form[paramResource], Audiences: form[paramAudience], Scopes: scopes,
		DPoP: proof,
	}
	if details := form.Get(paramAuthorizationDetails); details != "" {
		req.AuthorizationDetails = json.RawMessage(details)
	}
	return req, form.Get(paramSubjectTokenType), nil
}

// scopeDelimiter is what separates the tokens of a scope parameter
// (RFC 6749 §3.3).
const scopeDelimiter = " "

// The bytes a scope token is made of, NQCHAR (RFC 6749 Appendix A): every
// printable ASCII character but space, '"' and '\'.
const (
	nqcharFirst byte = 0x21
	nqcharLast  byte = 0x7e
	nqcharQuote byte = '"'
	nqcharSlash byte = '\\'
)

// parseScope reads a scope parameter: its tokens, split by spaces, extra
// spaces dropped. A token with any other byte — a tab, a line break, a
// quote, a backslash, anything not ASCII — is a malformed scope,
// ErrInvalidScope, never read as two scopes or kept as sent.
func parseScope(raw string) ([]string, error) {
	var scopes []string
	for token := range strings.SplitSeq(raw, scopeDelimiter) {
		if token == "" {
			continue
		}
		for i := range len(token) {
			if c := token[i]; c < nqcharFirst || c > nqcharLast || c == nqcharQuote || c == nqcharSlash {
				return nil, fmt.Errorf("%w: a scope token holds a byte RFC 6749 does not allow, %#x", ErrInvalidScope, c)
			}
		}
		scopes = append(scopes, token)
	}
	return scopes, nil
}

// readForm reads a request's form body, no larger than maxBytes, refusing
// any other body.
func readForm(w http.ResponseWriter, r *http.Request, maxBytes int64) (url.Values, error) {
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != formContentType {
		return nil, fmt.Errorf("%w: the body must be %s", ErrInvalidRequest, formContentType)
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	if err := r.ParseForm(); err != nil {
		return nil, errs.Errorf("%w: %w", ErrInvalidRequest, err)
	}
	dropEmpty(r.PostForm)
	return r.PostForm, nil
}

// dropEmpty removes the values sent empty, and a parameter left with none:
// a parameter sent without a value is treated as omitted (RFC 6749 §3.2).
func dropEmpty(form url.Values) {
	for name, values := range form {
		if kept := slices.DeleteFunc(values, func(v string) bool { return v == "" }); len(kept) > 0 {
			form[name] = kept
		} else {
			delete(form, name)
		}
	}
}

// proofOf is the request's DPoP proof, the zero Proof for none; more than
// one is refused.
func (h *Handler) proofOf(r *http.Request) (dpop.Proof, error) {
	switch proofs := r.Header.Values(headerDPoP); len(proofs) {
	case 0:
		return dpop.Proof{}, nil
	case 1:
		return dpop.Proof{JWT: proofs[0], Method: r.Method, URL: h.cfg.EndpointURL}, nil
	default:
		return dpop.Proof{}, fmt.Errorf("%w: %d DPoP headers", dpop.ErrInvalid, len(proofs))
	}
}

// checkForm checks a token exchange request's parameters, all but who sent
// it: the grant, the subject token and its type, the targets, and what this
// endpoint does not support.
func checkForm(form url.Values) error {
	for _, check := range []func(url.Values) error{
		checkRepeats, checkGrantType, checkTokenTypes, checkTargets, checkDetails,
	} {
		if err := check(form); err != nil {
			return err
		}
	}
	return nil
}

// checkRepeats refuses a parameter sent more than once that may not be.
func checkRepeats(form url.Values) error {
	for name, values := range form {
		if len(values) > 1 && !repeatable[name] {
			return fmt.Errorf("%w: %s sent %d times", ErrInvalidRequest, name, len(values))
		}
	}
	return nil
}

// checkGrantType refuses a grant other than token exchange, or one without
// a subject token.
func checkGrantType(form url.Values) error {
	if grant := form.Get(paramGrantType); grant != GrantTypeTokenExchange {
		if grant == "" {
			return fmt.Errorf("%w: %s required", ErrInvalidRequest, paramGrantType)
		}
		return fmt.Errorf("%w: %q", ErrUnsupportedGrantType, grant)
	}
	if form.Get(paramSubjectToken) == "" {
		return fmt.Errorf("%w: %s required", ErrInvalidRequest, paramSubjectToken)
	}
	return nil
}

// checkTokenTypes refuses a subject token of a type this endpoint does not
// exchange, an actor token, or a requested type it does not issue.
func checkTokenTypes(form url.Values) error {
	switch typ := form.Get(paramSubjectTokenType); typ {
	case TokenTypeAccessToken, TokenTypeJWT, IssuedTokenTypeCapability:
	default:
		return fmt.Errorf("%w: %s %q is not one this endpoint exchanges", ErrInvalidRequest, paramSubjectTokenType, typ)
	}
	if form.Has(paramActorToken) || form.Has(paramActorTokenType) {
		return fmt.Errorf("%w: %s is not supported", ErrInvalidRequest, paramActorToken)
	}
	if typ := form.Get(paramRequestedTokenType); typ != "" && typ != IssuedTokenTypeCapability {
		return fmt.Errorf("%w: %s %q is not the capability this endpoint issues", ErrInvalidRequest, paramRequestedTokenType, typ)
	}
	return nil
}

// checkTargets refuses a resource that is no absolute URI without a
// fragment (checkResources) before the client is authenticated, as
// Exchange and Narrow refuse it after.
func checkTargets(form url.Values) error {
	return checkResources(form[paramResource])
}

// checkDetails refuses authorization_details that is not a JSON array of
// objects, each naming its type (RFC 9396 §2).
func checkDetails(form url.Values) error {
	details := form.Get(paramAuthorizationDetails)
	if details == "" {
		return nil
	}
	var array []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(details), &array); err != nil {
		return fmt.Errorf("%w: %s is not a JSON array of objects", ErrInvalidAuthorizationDetails, paramAuthorizationDetails)
	}
	for i, detail := range array {
		var typ string
		if err := json.Unmarshal(detail[detailType], &typ); err != nil || typ == "" {
			return fmt.Errorf("%w: entry %d names no %s", ErrInvalidAuthorizationDetails, i, detailType)
		}
	}
	return nil
}

// authenticate is the client authenticate names for r. Its error is as
// authenticate returned it when it is or wraps ErrUnauthorizedClient or
// ErrServerError, and any other is ErrInvalidClient.
func authenticate(authenticate func(*http.Request) (Client, error), r *http.Request) (Client, error) {
	client, err := authenticate(r)
	switch {
	case err == nil:
		return client, nil
	case errors.Is(err, ErrUnauthorizedClient), errors.Is(err, ErrServerError):
		return Client{}, err
	case errors.Is(err, dpop.ErrReplayQuota):
		// A client past its share of the replay cache, by the assertion it
		// authenticated with: authenticated, but asked to retry later, not
		// told its credentials are wrong.
		return Client{}, err
	}
	return Client{}, errs.Errorf("%w: %w", ErrInvalidClient, err)
}

// logRefusal logs err, the reason the endpoint named refuses r before it
// reads further: at ERROR when it is the server's failure, WARN otherwise.
func logRefusal(r *http.Request, log *slog.Logger, endpoint string, err error) {
	if errors.Is(err, ErrServerError) {
		log.ErrorContext(r.Context(), endpoint+": server error", logsafe.Error("error", err))
		return
	}
	log.WarnContext(r.Context(), endpoint+" request refused", logsafe.Error("error", err))
}

// descriptionInvalidClient describes invalid_client, at either endpoint.
const descriptionInvalidClient = "The client could not be authenticated."

// descriptionTemporarilyUnavailable describes a client past its share of
// the replay cache, at either endpoint: by its DPoP proofs or its client
// assertions, whichever filled it.
const descriptionTemporarilyUnavailable = "Too many requests from this client; retry later."

// refusals is each refusal's status, code and description, the first
// matching rule answering.
var refusals = []struct {
	err         error
	status      int
	code        string
	description string
}{
	{dpop.ErrNonceRequired, http.StatusBadRequest, codeUseDPoPNonce, "The DPoP proof must carry the server's nonce."},
	{dpop.ErrRequired, http.StatusBadRequest, codeInvalidDPoPProof, "A DPoP proof is required."},
	{dpop.ErrInvalid, http.StatusBadRequest, codeInvalidDPoPProof, "The DPoP proof is invalid."},
	{dpop.ErrReplayed, http.StatusBadRequest, codeInvalidDPoPProof, "The DPoP proof was used before."},
	{dpop.ErrReplayQuota, http.StatusTooManyRequests, codeTemporarilyUnavailable, descriptionTemporarilyUnavailable},
	{ErrUnauthorizedClient, http.StatusBadRequest, codeUnauthorizedClient, "The client may not exchange tokens."},
	// The status challengeClient answers with, when it has a challenge.
	{ErrInvalidClient, http.StatusUnauthorized, codeInvalidClient, descriptionInvalidClient},
	{ErrUnsupportedGrantType, http.StatusBadRequest, codeUnsupportedGrantType, "Only token exchange is supported."},
	{ErrInvalidGrant, http.StatusBadRequest, codeInvalidGrant, "The subject token was refused."},
	// Ahead of ErrInvalidTarget, which it wraps: the first rule that matches
	// answers.
	{ErrTargetExchanged, http.StatusBadRequest, codeInvalidTarget, "The subject token was exchanged already, for another resource or audience."},
	{ErrInvalidTarget, http.StatusBadRequest, codeInvalidTarget, "The resource or audience was refused."},
	{ErrInvalidScope, http.StatusBadRequest, codeInvalidScope, "The scope was refused."},
	{ErrInvalidAuthorizationDetails, http.StatusBadRequest, codeInvalidAuthorizationDetails, "The authorization details were refused."},
	{ErrInvalidRequest, http.StatusBadRequest, codeInvalidRequest, "The request is malformed."},
	// Ahead of ErrServerError, whose family it is in.
	{ErrTemporarilyUnavailable, http.StatusServiceUnavailable, codeTemporarilyUnavailable, "The server cannot decide on the request now; retry later."},
	{ErrServerError, http.StatusInternalServerError, codeServerError, "The server could not decide on the request."},
}

// refuse answers err.
func (h *Handler) refuse(w http.ResponseWriter, r *http.Request, err error) {
	answer, ok := ErrorOf(err)
	if !ok || answer.Code == codeServerError {
		writeError(w, errorResponse{Status: http.StatusInternalServerError, Code: codeServerError}, h.cfg.Logger)
		return
	}
	switch answer.Code {
	case codeUseDPoPNonce:
		if !h.setNonce(w, r) {
			writeError(w, errorResponse{Status: http.StatusInternalServerError, Code: codeServerError}, h.cfg.Logger)
			return
		}
	case codeInvalidClient:
		answer.Status = challengeClient(w, r)
	}
	writeError(w, answer, h.cfg.Logger)
}

// setNonce sets the nonce a use_dpop_nonce answer carries, reporting false,
// and logging why, when there is none to give: the client could not satisfy
// the answer, so it is the server's failure (RFC 9449 §8).
func (h *Handler) setNonce(w http.ResponseWriter, r *http.Request) bool {
	nonce, err := h.nonce(r.Context())
	if err != nil {
		h.cfg.Logger.ErrorContext(r.Context(), "exchange: DPoP nonce", logsafe.Error("error", err))
		return false
	}
	if nonce == "" {
		h.cfg.Logger.ErrorContext(r.Context(), "exchange: a nonce is required, and no verifier issues one; give Config.Capabilities and Config.DPoP the same nonces")
		return false
	}
	w.Header().Set(headerDPoPNonce, nonce)
	return true
}

// challengeClient answers a client not authenticated: it sets the challenge
// in the scheme of r's Authorization header, with the realm, and is 401
// (RFC 6749 §5.2, RFC 7617 §2); with no scheme in one it is 400, since a 401
// must carry a challenge (RFC 9110 §15.5.2).
func challengeClient(w http.ResponseWriter, r *http.Request) int {
	authorization := r.Header.Get(headerAuthorization)
	scheme := authorization
	if end := strings.IndexAny(authorization, schemeEnd); end >= 0 {
		scheme = authorization[:end]
	}
	if scheme == "" || strings.ContainsFunc(scheme, func(c rune) bool { return !tokenChar(c) }) {
		return http.StatusBadRequest
	}
	w.Header().Set(headerWWWAuthenticate, scheme+" realm="+quote(limes.DefaultRealm))
	return http.StatusUnauthorized
}

// tokenChar reports whether RFC 9110 §5.6.2 allows c in a token.
func tokenChar(c rune) bool {
	return c < utf8.RuneSelf && (unicode.IsLetter(c) || unicode.IsDigit(c) || strings.ContainsRune(tokenSymbols, c))
}

// nonce is the DPoP nonce a use_dpop_nonce answer carries: Config.DPoP's,
// or, with none, that of Config.Capabilities' verifier, whose proof check
// asked for it. It is empty when neither issues nonces.
func (h *Handler) nonce(ctx context.Context) (string, error) {
	cfg := h.cfg.Exchanger.cfg
	switch {
	case cfg.DPoP != nil:
		return cfg.DPoP.Nonce(ctx)
	case cfg.Capabilities != nil:
		return cfg.Capabilities.DPoPNonce(ctx)
	}
	return "", nil
}

// write writes body as a token endpoint's JSON response.
func (h *Handler) write(w http.ResponseWriter, status int, body any) {
	writeJSON(w, status, body, h.cfg.Logger)
}

// writeError writes answer as writeJSON does, with its Retry-After.
func writeError(w http.ResponseWriter, answer errorResponse, log *slog.Logger) {
	if answer.RetryAfter > 0 {
		w.Header().Set(headerRetryAfter, strconv.FormatInt(int64((answer.RetryAfter+time.Second-1)/time.Second), 10))
	}
	writeJSON(w, answer.Status, answer, log)
}

// writeJSON writes body as a JSON response no cache keeps, as a token
// endpoint's (RFC 6749 §5.1) and an introspection endpoint's (RFC 7662 §2.2)
// must be, logging a write that fails.
func writeJSON(w http.ResponseWriter, status int, body any, log *slog.Logger) {
	w.Header().Set("Content-Type", jsonContentType)
	w.Header().Set("Cache-Control", cacheNoStore)
	w.Header().Set("Pragma", pragmaNoCache)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Error("exchange: write response", logsafe.Error("error", err))
	}
}
