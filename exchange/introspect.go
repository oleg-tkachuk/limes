package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
)

// The introspection request's parameters (RFC 7662 §2.1).
const (
	paramToken         = "token"
	paramTokenTypeHint = "token_type_hint"
)

// AuthorizationDetailsTypeCaveats is the RFC 9396 type of the
// authorization_details entry an introspection answer carries, as does a
// token response to a request with authorization_details: an active
// capability's caveats, its members those of the token's limes_caveats claim.
const AuthorizationDetailsTypeCaveats = "https://github.com/oleg-tkachuk/limes/exchange#caveats"

// detailType is the member naming an authorization_details entry's type
// (RFC 9396 §2).
const detailType = "type"

// IntrospectionConfig configures an IntrospectionHandler.
type IntrospectionConfig struct {
	// Verifier introspects the tokens: limes.Verifier.IntrospectFor with
	// the client's Audiences, limes.Verifier.Introspect under AnyAudience.
	// Required.
	Verifier *limes.Verifier
	// Authenticate authenticates the resource server or gateway asking, as
	// RFC 7662 §2.1 requires, so the endpoint is no oracle for whoever holds
	// a token. An error that is or wraps ErrUnauthorizedClient refuses one
	// authenticated but not allowed to introspect: 400 unauthorized_client.
	// One that is or wraps ErrServerError is answered 500 server_error, or, when
	// it wraps a dependency's outage, 503 temporarily_unavailable
	// (ErrTemporarilyUnavailable); one
	// that wraps dpop.ErrReplayQuota, 429 temporarily_unavailable; and any
	// other error refuses it as ErrInvalidClient, each as the token endpoint
	// answers it (HandlerConfig.Authenticate). Required.
	Authenticate func(r *http.Request) (Client, error)
	// Audiences are the audiences of the tokens a client may learn about
	// (RFC 7662 §4): a token whose aud names none of them is answered
	// inactive, so one resource server learns nothing of tokens meant for
	// another. Required, unless AnyAudience.
	Audiences func(Client) []string
	// AnyAudience lets any authenticated client learn about any token, its
	// caveats among it: for an endpoint only one resource server, or
	// gateways trusted with every audience, can reach. It excludes
	// Audiences.
	AnyAudience bool
	// MaxBodyBytes bounds the request body. Zero: DefaultMaxBodyBytes;
	// negative is refused.
	MaxBodyBytes int64
	// Logger logs every answer: active at INFO, inactive at WARN with the
	// reason, the server's failures at ERROR, as is a Biscuit copy answered
	// inactive because Verifier does not meter copies. Nil: slog.Default().
	Logger *slog.Logger
}

// IntrospectionHandler is an RFC 7662 token introspection endpoint, for a
// gateway that does not read capability tokens itself: it answers whether a
// token is active, and what it is.
type IntrospectionHandler struct {
	cfg IntrospectionConfig
}

// NewIntrospectionHandler builds an IntrospectionHandler, refusing with
// limes.ErrInvalidConfig a config without a verifier or a client
// authenticator, one that names neither the audiences each client may learn
// about nor AnyAudience, or both, or a negative MaxBodyBytes.
func NewIntrospectionHandler(cfg IntrospectionConfig) (*IntrospectionHandler, error) {
	switch {
	case cfg.Verifier == nil:
		return nil, fmt.Errorf("%w: exchange: IntrospectionConfig.Verifier required", limes.ErrInvalidConfig)
	case cfg.Authenticate == nil:
		return nil, fmt.Errorf("%w: exchange: IntrospectionConfig.Authenticate required", limes.ErrInvalidConfig)
	case cfg.Audiences == nil && !cfg.AnyAudience:
		return nil, fmt.Errorf("%w: exchange: IntrospectionConfig.Audiences required, or AnyAudience", limes.ErrInvalidConfig)
	case cfg.Audiences != nil && cfg.AnyAudience:
		return nil, fmt.Errorf("%w: exchange: IntrospectionConfig.Audiences beside AnyAudience", limes.ErrInvalidConfig)
	case cfg.MaxBodyBytes < 0:
		return nil, fmt.Errorf("%w: exchange: IntrospectionConfig.MaxBodyBytes is negative", limes.ErrInvalidConfig)
	}
	if cfg.MaxBodyBytes == 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &IntrospectionHandler{cfg: cfg}, nil
}

// introspection is an answer (RFC 7662 §2.2): active alone for a token that
// is not, so nothing about it leaks; for one that is, its standard members,
// sub and act as the token names them (RFC 8693 §4.1), cnf when it is bound
// (RFC 9449 §6.2), client_id when it names one, and what it allows as one
// authorization_details entry (RFC 9396 §9.2).
type introspection struct {
	Active    bool     `json:"active"`
	Issuer    string   `json:"iss,omitempty"`
	Subject   string   `json:"sub,omitempty"`
	Audience  []string `json:"aud,omitempty"`
	ExpiresAt int64    `json:"exp,omitempty"`
	IssuedAt  int64    `json:"iat,omitempty"`
	NotBefore int64    `json:"nbf,omitempty"`
	ID        string   `json:"jti,omitempty"`
	// ClientID is the client the capability's grant began with, which a
	// delegated child keeps, not the client presenting it; sub and act name
	// the holders.
	ClientID  string `json:"client_id,omitempty"`
	TokenType string `json:"token_type,omitempty"`
	Cnf       *cnf   `json:"cnf,omitempty"`
	Act       *act   `json:"act,omitempty"`
	// AuthorizationDetails holds one entry, of AuthorizationDetailsTypeCaveats.
	AuthorizationDetails []json.RawMessage `json:"authorization_details,omitempty"`
}

// act is RFC 8693 §4.1's actor: the party acting, and nested within it the
// party that acted before it.
type act struct {
	Subject string `json:"sub"`
	Act     *act   `json:"act,omitempty"`
}

// actingOf is the sub and act of an answer about c: the principal it acts
// on behalf of, acted for by its holder and the holders it was delegated
// through, nearest first; or its holder alone, acting for itself.
func actingOf(c limes.Capability) (string, *act) {
	if c.OnBehalfOf == nil {
		return c.Subject.Subject, nil
	}
	actor := &act{Subject: c.Subject.Subject}
	at := actor
	for _, prior := range c.PriorActors {
		at.Act = &act{Subject: prior}
		at = at.Act
	}
	return c.OnBehalfOf.Subject, actor
}

// cnf is a bound token's confirmation (RFC 7800, RFC 9449 §6.2).
type cnf struct {
	JKT string `json:"jkt"`
}

// ServeHTTP answers an introspection request.
func (h *IntrospectionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	log := h.cfg.Logger
	token, client, err := h.readRequest(w, r)
	if err != nil {
		logRefusal(r, log, "introspection", err)
		h.refuse(w, r, err)
		return
	}
	log = log.With(logsafe.String("client", client.ID))
	served := h.served(client)
	if !h.cfg.AnyAudience && len(served) == 0 {
		log.WarnContext(r.Context(), "introspection: the client serves no audience; answered inactive")
		writeJSON(w, http.StatusOK, introspection{Active: false}, log)
		return
	}
	got, err := h.introspect(r.Context(), token, served)
	switch {
	case errors.Is(err, limes.ErrUnauthenticated):
		log.WarnContext(r.Context(), "introspection: token inactive", logsafe.Error("reason", err))
		writeJSON(w, http.StatusOK, introspection{Active: false}, log)
	case errors.Is(err, limes.ErrCopyCountersNotMetered):
		// A copy whose limits this verifier does not count is no token it
		// vouches for, as Verify refuses it; answering it active would state
		// the capability's wider limits as the copy's.
		log.ErrorContext(r.Context(), "introspection: a copy's limits need a verifier with MeterCopies; answered inactive", logsafe.Error("reason", err))
		writeJSON(w, http.StatusOK, introspection{Active: false}, log)
	case err != nil:
		// An outage must not read as a token gone inactive: the gateway
		// would refuse every request as if every token were revoked.
		log.ErrorContext(r.Context(), "introspection failed", logsafe.Error("error", err))
		writeError(w, serverFailure(err), log)
	default:
		h.answerActive(r.Context(), w, log, got)
	}
}

// served is the non-empty audiences client serves, none under AnyAudience.
func (h *IntrospectionHandler) served(client Client) []string {
	if h.cfg.AnyAudience {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(h.cfg.Audiences(client)), func(aud string) bool { return aud == "" })
}

// introspect asks the verifier about token: about a token of any audience
// under AnyAudience, otherwise only about one naming an audience in served.
// The verifier refuses any other token as limes.ErrAudienceMismatch before
// its revocation lookup, so the answer for a foreign token is the same
// whether the revocation store can answer or not, and whether its signature
// verified or not.
func (h *IntrospectionHandler) introspect(ctx context.Context, token string, served []string) (limes.Introspection, error) {
	if h.cfg.AnyAudience {
		return h.cfg.Verifier.Introspect(ctx, token)
	}
	return h.cfg.Verifier.IntrospectFor(ctx, limes.IntrospectRequest{Token: token, Audiences: served})
}

// answerActive writes the answer for an active token: its standard
// members, who it acts for, its binding, and its caveats.
func (h *IntrospectionHandler) answerActive(ctx context.Context, w http.ResponseWriter, log *slog.Logger, got limes.Introspection) {
	c := got.Capability
	detail, err := caveatsDetail(effectiveCaveats(c.Caveats, got.Copies))
	if err != nil {
		log.ErrorContext(ctx, "introspection: encode caveats", slog.String("capability", c.ID.String()), logsafe.Error("error", err))
		writeJSON(w, http.StatusInternalServerError, errorResponse{Code: codeServerError}, log)
		return
	}
	sub, actor := actingOf(c)
	answer := introspection{
		Active: true, Issuer: c.Issuer, Subject: sub, Act: actor, Audience: c.Audience,
		ExpiresAt: c.ExpiresAt.Unix(), IssuedAt: c.IssuedAt.Unix(), ID: c.ID.String(), ClientID: c.ClientID,
		TokenType: TokenTypeBearer, AuthorizationDetails: []json.RawMessage{detail},
	}
	if !c.NotBefore.IsZero() {
		answer.NotBefore = c.NotBefore.Unix()
	}
	if c.ConfirmationJKT != "" {
		answer.TokenType, answer.Cnf = TokenTypeDPoP, &cnf{JKT: c.ConfirmationJKT}
	}
	log.InfoContext(ctx, "introspection: token active",
		slog.String("capability", answer.ID), slog.String("token_type", answer.TokenType))
	writeJSON(w, http.StatusOK, answer, log)
}

// effectiveCaveats are c with each request and budget ceiling lowered to the
// tightest a copy's blocks set, so an answer about a Biscuit copy states no
// more than the copy may spend. A copy's limit only narrows: it is never
// Unlimited, and one above the capability's leaves the capability's.
func effectiveCaveats(c limes.Caveats, copies []limes.CopyCeiling) limes.Caveats {
	for _, cc := range copies {
		if r := cc.Requests; r != nil && (c.Requests.Unlimited || r.Max < c.Requests.Max) {
			c.Requests = limes.RequestCeiling{Max: r.Max}
		}
		if b := cc.Budget; b != nil && (c.Budget.Unlimited || b.Max < c.Budget.Max) {
			c.Budget.Max, c.Budget.Unlimited = b.Max, false
		}
	}
	return c
}

// caveatsDetail is c as an authorization_details entry: the members of the
// limes_caveats claim, under AuthorizationDetailsTypeCaveats.
func caveatsDetail(c limes.Caveats) (json.RawMessage, error) {
	raw, err := limes.MarshalCaveats(c)
	if err != nil {
		return nil, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	typ, err := json.Marshal(AuthorizationDetailsTypeCaveats)
	if err != nil {
		return nil, err
	}
	members[detailType] = typ
	return json.Marshal(members)
}

// readRequest reads and authenticates an introspection request: its token,
// and who asks. token_type_hint is read and ignored (§2.1).
func (h *IntrospectionHandler) readRequest(w http.ResponseWriter, r *http.Request) (string, Client, error) {
	if _, err := readForm(w, r, h.cfg.MaxBodyBytes); err != nil {
		return "", Client{}, err
	}
	for _, name := range []string{paramToken, paramTokenTypeHint} {
		if len(r.PostForm[name]) > 1 {
			return "", Client{}, fmt.Errorf("%w: %s sent %d times", ErrInvalidRequest, name, len(r.PostForm[name]))
		}
	}
	token := r.PostForm.Get(paramToken)
	if token == "" {
		return "", Client{}, fmt.Errorf("%w: %s required", ErrInvalidRequest, paramToken)
	}
	client, err := authenticate(h.cfg.Authenticate, r)
	if err != nil {
		return "", Client{}, err
	}
	return token, client, nil
}

// serverFailure is the answer to err, the server's failure to decide:
// ErrTemporarilyUnavailable's when a dependency did not answer, and a bare
// server_error otherwise.
func serverFailure(err error) errorResponse {
	if answer, ok := ErrorOf(serverError(err)); ok && answer.Code == codeTemporarilyUnavailable {
		return answer
	}
	return errorResponse{Status: http.StatusInternalServerError, Code: codeServerError}
}

// refuse answers a request that could not be read or authenticated.
func (h *IntrospectionHandler) refuse(w http.ResponseWriter, r *http.Request, err error) {
	answer := errorResponse{Status: http.StatusBadRequest, Code: codeInvalidRequest, Description: "The request is malformed."}
	switch {
	case errors.Is(err, ErrServerError):
		answer = serverFailure(err)
	case errors.Is(err, ErrUnauthorizedClient):
		answer.Code, answer.Description = codeUnauthorizedClient, "The client may not introspect tokens."
	case errors.Is(err, dpop.ErrReplayQuota):
		answer = errorResponse{Status: http.StatusTooManyRequests, Code: codeTemporarilyUnavailable, Description: descriptionTemporarilyUnavailable, RetryAfter: retryAfter}
	case errors.Is(err, ErrInvalidClient):
		answer = errorResponse{Status: challengeClient(w, r), Code: codeInvalidClient, Description: descriptionInvalidClient}
	}
	writeError(w, answer, h.cfg.Logger)
}
