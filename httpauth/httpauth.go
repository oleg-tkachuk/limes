// Package httpauth authorizes every request to an HTTP resource server with a
// capability, as docs/guide.md's "Authorize every call" does by hand: it
// reads the Authorization and DPoP fields, has a limes.Verifier authorize the
// call, and answers a refusal the RFC 6750 / RFC 9449 / RFC 9457 way. The
// handler it wraps runs only for an authorized request, and reads the
// capability from the request's context (FromContext).
package httpauth

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"
)

// Config is what Middleware authorizes a request with.
type Config struct {
	// Verifier authorizes the request and answers a refusal. Required.
	Verifier *limes.Verifier
	// Audience is the service the requests are for: the token's audience
	// must include it (limes.VerifyRequest.Audience). Required.
	Audience string
	// Check is what the request asks the capability to allow. Required. An
	// error it returns is answered as Verifier.ErrorResponse answers it: a
	// limes refusal as that refusal, any other error 500, without its text.
	// A request no capability could allow is better routed past the
	// middleware than refused here.
	Check func(r *http.Request) (limes.CheckRequest, error)
	// RequestURL is the request's absolute URL as the client sent it, which
	// a key-bound capability's proof must name (RFC 9449 §4.3). Nil is the
	// URL this server saw: https when the connection is TLS, http
	// otherwise, then r.Host and r.URL. Behind a proxy that changes the
	// scheme, host or path, set it, from what the proxy is trusted to say;
	// X-Forwarded-* is never read by default, since any client can send it.
	RequestURL func(r *http.Request) string
	// ClientAddr is the client's address, which a capability constrained to
	// source networks is held to. Nil is r.RemoteAddr's address, the zero
	// address when it has none. Behind a proxy, set it, as RequestURL.
	ClientAddr func(r *http.Request) netip.Addr
}

// Middleware is an http.Handler middleware that authorizes each request with
// cfg before next serves it, or refuses it with Verifier.ErrorResponse.
// next reads the capability with FromContext. A config without its
// verifier, audience or check is limes.ErrInvalidConfig.
func Middleware(cfg Config) (func(next http.Handler) http.Handler, error) {
	switch {
	case cfg.Verifier == nil:
		return nil, fmt.Errorf("%w: httpauth: Config.Verifier required", limes.ErrInvalidConfig)
	case cfg.Audience == "":
		return nil, fmt.Errorf("%w: httpauth: Config.Audience required", limes.ErrInvalidConfig)
	case cfg.Check == nil:
		return nil, fmt.Errorf("%w: httpauth: Config.Check required", limes.ErrInvalidConfig)
	}
	if cfg.RequestURL == nil {
		cfg.RequestURL = RequestURL
	}
	if cfg.ClientAddr == nil {
		cfg.ClientAddr = ClientAddr
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			granted, scheme, err := cfg.authorize(r)
			if err != nil {
				limes.WriteErrorResponse(w, cfg.Verifier.ErrorResponse(r.Context(), err, scheme))
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), capabilityKey{}, granted)))
		})
	}, nil
}

// authorize is the guide's flow for r: every Authorization and DPoP field,
// not the first, so that two are refused rather than one chosen (RFC 9449
// §4.3, §7.2). It returns the scheme the token came under, for the answer.
func (cfg Config) authorize(r *http.Request) (limes.VerifiedCapability, limes.AuthScheme, error) {
	scheme, token, err := limes.ParseAuthorizationValues(r.Header.Values(limes.AuthorizationHeader))
	if err != nil {
		return limes.VerifiedCapability{}, scheme, err
	}
	proof, err := dpop.SingleProof(r.Header.Values(dpop.Header))
	if err != nil {
		return limes.VerifiedCapability{}, scheme, err
	}
	check, err := cfg.Check(r)
	if err != nil {
		return limes.VerifiedCapability{}, scheme, err
	}
	granted, err := cfg.Verifier.Authorize(r.Context(), limes.AuthorizeRequest{
		Verify: limes.VerifyRequest{
			Token: token, Scheme: scheme, Audience: cfg.Audience,
			DPoP: dpop.Proof{JWT: proof, Method: r.Method, URL: cfg.RequestURL(r)},
		},
		Check:      check,
		ClientAddr: cfg.ClientAddr(r),
	})
	return granted, scheme, err
}

// capabilityKey is the context key Middleware stores the capability under.
type capabilityKey struct{}

// FromContext is the capability Middleware authorized the request with, and
// whether ctx, or the context it was derived from, carries one.
func FromContext(ctx context.Context) (limes.VerifiedCapability, bool) {
	granted, ok := ctx.Value(capabilityKey{}).(limes.VerifiedCapability)
	return granted, ok
}

// RequestURL is the absolute URL r was made to, as this server saw it: https
// when its connection is TLS, http otherwise, then r.Host and r.URL's path
// and query. It is Config.RequestURL's default, and trusts no header but
// Host.
func RequestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	u := *r.URL
	u.Scheme, u.Host, u.User, u.Fragment = scheme, r.Host, nil, ""
	return u.String()
}

// ClientAddr is r.RemoteAddr's address, unmapped from IPv6 when it is an
// IPv4 one; the zero address when RemoteAddr holds none. It is
// Config.ClientAddr's default.
func ClientAddr(r *http.Request) netip.Addr {
	addrPort, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr().Unmap()
}
