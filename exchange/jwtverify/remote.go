package jwtverify

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/httprc/v3/errsink"
	"github.com/lestrrat-go/jwx/v4/jwk"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/internal/httpsurl"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
	"github.com/oleg-tkachuk/limes/jwks"
)

// remoteWorkers is how many fetches of the key set may run at once: it is
// one document.
const remoteWorkers = 1

// The reasons a token starts a fetch, as logged.
const (
	reasonUnknownKID = "unknown kid"
	reasonNoKeys     = "no usable key set"
	reasonRefresh    = "Refresh called"
)

// RemoteKeysConfig configures NewRemoteKeys. The zero intervals are those a
// limes verifier's jwks.Remote keeps by default for the issuer's own keys,
// so the two fail alike.
type RemoteKeysConfig struct {
	// URL is the identity provider's JWKS endpoint: an https URL with a
	// host, as over anything else whoever sits on the path chooses the
	// keys, and so the subject tokens the exchange accepts. Required.
	URL string
	// Client fetches it. Nil: a client bounded by
	// jwks.DefaultFetchTimeout. Whatever its own redirect policy, a
	// redirect to another scheme or host is refused, on a copy of it.
	Client *http.Client
	// RefreshInterval is how often the set is fetched in the background,
	// whatever the endpoint's Cache-Control says: a set fetched less often
	// could go past MaxStale while the endpoint is well. Default
	// jwks.DefaultRefreshInterval.
	RefreshInterval time.Duration
	// MinRefreshInterval is how soon after a fetch a token started has
	// ended a token may start the next, its kid unknown or no usable set
	// held: a stream of tokens with made-up kids fetches no more often.
	// Default jwks.DefaultMinRefreshInterval.
	MinRefreshInterval time.Duration
	// MaxStale is how long the last fetched set is served while fetches
	// fail; past it the keys are jwks.ErrUnavailable. Default
	// jwks.DefaultMaxStale.
	MaxStale time.Duration
	// MaxDocumentBytes caps the document fetched. Default
	// jwks.DefaultMaxDocumentBytes.
	MaxDocumentBytes int
	// Logger logs the fetches a token or Refresh starts, every failed
	// fetch, Block, Unblock, and each token refused for a blocked kid.
	// Nil: slog.Default().
	Logger *slog.Logger
}

// setDefaults gives cfg's unset members their defaults.
func (cfg *RemoteKeysConfig) setDefaults() {
	if cfg.Client == nil {
		cfg.Client = defaultKeysClient()
	}
	cfg.RefreshInterval = cmp.Or(cfg.RefreshInterval, jwks.DefaultRefreshInterval)
	cfg.MinRefreshInterval = cmp.Or(cfg.MinRefreshInterval, jwks.DefaultMinRefreshInterval)
	cfg.MaxStale = cmp.Or(cfg.MaxStale, jwks.DefaultMaxStale)
	cfg.MaxDocumentBytes = cmp.Or(cfg.MaxDocumentBytes, jwks.DefaultMaxDocumentBytes)
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
}

// NewRemoteKeys is a KeySource of the JWK Set at cfg.URL, fetched in the
// background every cfg.RefreshInterval until ctx is done. It refuses with
// limes.ErrInvalidConfig a config without a URL or whose URL is not https
// with a host, a negative interval or MaxDocumentBytes, or intervals that do
// not nest: MinRefreshInterval ≤ RefreshInterval ≤ MaxStale. It does not wait
// for the first fetch. A token naming a kid the set does not hold, or
// arriving while no usable set is held, fetches it again at once, within
// cfg.MinRefreshInterval; tokens that wait behind a fetch take its outcome.
// While the last fetch failed, with none succeeding since, such a kid is an
// error wrapping jwks.ErrUnavailable rather than a refused token: it may be
// a key rotated in meanwhile. The last set fetched is served while the
// endpoint is out of reach, for at most cfg.MaxStale; never fetched or past
// that, the keys are an error wrapping jwks.ErrUnavailable, the server's.
func NewRemoteKeys(ctx context.Context, cfg RemoteKeysConfig) (*KeySource, error) {
	r, err := newRemote(ctx, cfg, time.Now)
	if err != nil {
		return nil, err
	}
	return r.source(), nil
}

// RemoteKeys is NewRemoteKeys over rawURL and client, every other member of
// its config the default.
func RemoteKeys(ctx context.Context, rawURL string, client *http.Client) (*KeySource, error) {
	return NewRemoteKeys(ctx, RemoteKeysConfig{URL: rawURL, Client: client})
}

// checkIntervals refuses negative members of cfg, its defaults set, and
// intervals that do not nest, as jwks.NewRemote does.
func (cfg *RemoteKeysConfig) checkIntervals() error {
	if cfg.RefreshInterval < 0 || cfg.MinRefreshInterval < 0 || cfg.MaxStale < 0 || cfg.MaxDocumentBytes < 0 {
		return errs.Config("jwtverify: RemoteKeysConfig intervals and MaxDocumentBytes must not be negative")
	}
	if cfg.MinRefreshInterval > cfg.RefreshInterval || cfg.RefreshInterval > cfg.MaxStale {
		return errs.Config("jwtverify: RemoteKeysConfig needs MinRefreshInterval (%s) ≤ RefreshInterval (%s) ≤ MaxStale (%s)",
			cfg.MinRefreshInterval, cfg.RefreshInterval, cfg.MaxStale)
	}
	return nil
}

// newRemote is NewRemoteKeys' key set, its ages told by the clock now.
func newRemote(ctx context.Context, cfg RemoteKeysConfig, now func() time.Time) (*remote, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("%w: jwtverify: RemoteKeys: url required", limes.ErrInvalidConfig)
	}
	cfg.setDefaults()
	if err := cfg.checkIntervals(); err != nil {
		return nil, err
	}
	log := cfg.Logger
	u, err := parseKeysURL(cfg.URL)
	if err != nil {
		log.WarnContext(ctx, "jwtverify: refused the identity provider's JWKS URL", logsafe.Error("error", err))
		return nil, err
	}
	client := httpsurl.SameOrigin(cfg.Client)
	// httprc and jwx quote the URL they fetch in their errors, which are
	// logged and returned: they get it without its userinfo, which goes
	// to the server as the Basic auth net/http would derive from it.
	fetched := *u
	if fetched.User != nil {
		client.Transport = userinfoAuth{next: client.Transport, host: u.Host, user: u.User}
		fetched.User = nil
	}
	r := &remote{
		cfg: cfg, url: fetched.String(), endpoint: u.Redacted(), now: now,
		log:        log.With(slog.String("jwks_url", u.Redacted())),
		refetching: make(chan struct{}, 1),
	}
	ctrl, err := httprc.NewClient(httprc.WithWorkers(remoteWorkers), httprc.WithErrorSink(errsink.NewFunc(r.fetchFailed))).Start(ctx)
	if err != nil {
		return nil, fmt.Errorf("jwtverify: RemoteKeys: %w", err)
	}
	r.ctrl = ctrl
	r.resource, err = httprc.NewResource[jwk.Set](r.url, httprc.TransformFunc[jwk.Set](r.transform),
		httprc.WithHTTPClient(client), httprc.WithMinInterval(cfg.RefreshInterval), httprc.WithMaxInterval(cfg.RefreshInterval))
	if err != nil {
		return nil, errs.Errorf("%w: jwtverify: RemoteKeys %s: %w", limes.ErrInvalidConfig, r.endpoint, err)
	}
	if err := ctrl.Add(ctx, r.resource, httprc.WithWaitReady(false)); err != nil {
		return nil, errs.Errorf("%w: jwtverify: RemoteKeys %s: %w", limes.ErrInvalidConfig, r.endpoint, err)
	}
	return r, nil
}

// defaultKeysClient is the client RemoteKeys fetches with when given none:
// jwks.Remote's, bounded by jwks.DefaultFetchTimeout, over the default
// transport, so a deployment's proxy settings apply as they do to the
// issuer's own keys.
func defaultKeysClient() *http.Client {
	return &http.Client{Timeout: jwks.DefaultFetchTimeout}
}

// source is the KeySource of r.
func (r *remote) source() *KeySource {
	return &KeySource{keys: r.keys, refetch: r.refetchUnknownKID, refresh: r.refresh, log: r.log}
}

// remote is RemoteKeys' key set: the document httprc keeps fetching, and
// when it was last fetched.
type remote struct {
	cfg RemoteKeysConfig
	// url is the URL fetched, without the userinfo RemoteKeys was given,
	// which userinfoAuth sends.
	url string
	// endpoint is the URL RemoteKeys was given with any password masked,
	// the form an error and a log line name.
	endpoint string
	ctrl     httprc.Controller
	resource *httprc.ResourceBase[jwk.Set]
	now      func() time.Time
	log      *slog.Logger

	mu        sync.Mutex
	fetchedAt time.Time // when a set was last fetched and read; zero for never
	// fetchErr is why the last fetch failed, nil once one has succeeded
	// since: while it is set, a kid the held set lacks may be one the
	// identity provider rotated in, so it is not refused as unknown.
	fetchErr error

	// refetching holds one token while a token's fetch runs, until the
	// fetch ends whether or not its caller waits; a channel so a caller
	// waiting behind it gives up when its context does.
	refetching chan struct{}
	// lastRefetch is when the last fetch a token or Refresh started
	// ended; held by refetching.
	lastRefetch time.Time
}

// transform reads a fetched JWK Set document, no larger than
// MaxDocumentBytes, as jwks.Remote caps the issuer's own, recording when it was read.
func (r *remote) transform(_ context.Context, res *http.Response) (jwk.Set, error) {
	body, err := io.ReadAll(http.MaxBytesReader(nil, res.Body, int64(r.cfg.MaxDocumentBytes)))
	if err != nil {
		return nil, fmt.Errorf("jwtverify: reading the JWK Set at %s: %w", r.endpoint, err)
	}
	set, err := jwk.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("jwtverify: parsing the JWK Set at %s: %w", r.endpoint, err)
	}
	r.mu.Lock()
	r.fetchedAt = r.now()
	r.fetchErr = nil
	r.mu.Unlock()
	return set, nil
}

// failed records err as why the last fetch failed.
func (r *remote) failed(err error) {
	r.mu.Lock()
	r.fetchErr = err
	r.mu.Unlock()
}

// lastFetchErr is why the last fetch failed, nil when it succeeded.
func (r *remote) lastFetchErr() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fetchErr
}

// fetchFailed logs a background fetch that failed, and the set served
// meanwhile, if any.
func (r *remote) fetchFailed(ctx context.Context, err error) {
	r.failed(err)
	fetchedAt := r.lastFetched()
	if fetchedAt.IsZero() {
		r.log.WarnContext(ctx, "jwtverify: fetching the identity provider's keys failed; none held", logsafe.Error("error", err))
		return
	}
	r.log.WarnContext(ctx, "jwtverify: fetching the identity provider's keys failed; serving the last set fetched",
		slog.Time("fetched_at", fetchedAt), slog.Time("served_until", fetchedAt.Add(r.cfg.MaxStale)), logsafe.Error("error", err))
}

// lastFetched is when a set was last fetched and read, zero for never.
func (r *remote) lastFetched() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fetchedAt
}

// keys is the set held, fetched again first when none usable is.
func (r *remote) keys(ctx context.Context) (jwk.Set, error) {
	if set, err := r.current(); err == nil {
		return set, nil
	}
	return r.refetch(ctx, reasonNoKeys)
}

// refetchUnknownKID is the set fetched again for a token naming a kid the
// set held does not.
func (r *remote) refetchUnknownKID(ctx context.Context) (jwk.Set, error) {
	return r.refetch(ctx, reasonUnknownKID)
}

// current is the set held, refused when there is none or it is older than
// MaxStale.
func (r *remote) current() (jwk.Set, error) {
	set := r.resource.Resource()
	fetchedAt := r.lastFetched()
	if set == nil || fetchedAt.IsZero() {
		return nil, fmt.Errorf("%w: jwtverify: the identity provider's keys at %s were never fetched", jwks.ErrUnavailable, r.endpoint)
	}
	if age := r.now().Sub(fetchedAt); age > r.cfg.MaxStale {
		return nil, fmt.Errorf("%w: jwtverify: the identity provider's keys at %s were fetched %s ago, past %s", jwks.ErrUnavailable, r.endpoint, age, r.cfg.MaxStale)
	}
	return set, nil
}

// refetch fetches the set again for a token, unless a fetch ended within
// MinRefreshInterval, and is the set then held. One fetch runs at a time: a
// caller arriving during one waits for it and takes its outcome, as the
// interval runs from the fetch's end. While
// the last fetch failed, with none succeeding since, it is
// jwks.ErrUnavailable even when the fetch is skipped, as jwks.Remote is: a
// token's kid the held set lacks may be one rotated in meanwhile, and
// refusing the token would blame it for the endpoint's failure.
//
// The fetch runs apart from the caller that started it, bounded by
// jwks.DefaultFetchTimeout rather than by the caller's context, as
// jwks.Remote's does: httprc sends a fetch it has taken whatever its
// caller does, so a caller that gives up neither escapes
// MinRefreshInterval nor makes the endpoint look failed; it leaves a
// fetch in flight, which the next caller waits for.
func (r *remote) refetch(ctx context.Context, reason string) (jwk.Set, error) {
	if err := r.takeRefetch(ctx); err != nil {
		return nil, err
	}
	if last := r.lastRefetch; !last.IsZero() && r.now().Sub(last) < r.cfg.MinRefreshInterval {
		<-r.refetching
		r.log.DebugContext(ctx, "jwtverify: not fetching the identity provider's keys again so soon", slog.String("reason", reason),
			slog.Time("last_fetch_ended", last))
		return r.heldAfterRefetch()
	}
	if err := r.fetchNow(ctx, reason); err != nil {
		return nil, err
	}
	return r.current()
}

// refresh fetches the set for KeySource.Refresh, whenever the last fetch
// was: behind one in flight, which may have started before the key was
// withdrawn, it fetches again.
func (r *remote) refresh(ctx context.Context) error {
	if err := r.takeRefetch(ctx); err != nil {
		return err
	}
	return r.fetchNow(ctx, reasonRefresh)
}

// takeRefetch takes the refetching token, or fails once ctx is done.
func (r *remote) takeRefetch(ctx context.Context) error {
	select {
	case r.refetching <- struct{}{}:
	case <-ctx.Done():
		return r.gaveUp(ctx)
	}
	// select picks at random between two ready cases: a caller already
	// done may have won the slot.
	if ctx.Err() != nil {
		<-r.refetching
		return r.gaveUp(ctx)
	}
	return nil
}

// fetchNow fetches the set for a caller holding the refetching token, which
// the fetch gives back when it ends, and waits for it while ctx lasts.
func (r *remote) fetchNow(ctx context.Context, reason string) error {
	r.log.InfoContext(ctx, "jwtverify: fetching the identity provider's keys", slog.String("reason", reason))
	done := make(chan error, 1)
	go func() {
		// The token goes back before the result is sent: a caller woken
		// by it may start the next fetch at once.
		done <- r.runFetch(ctx, reason)
	}()
	select {
	case err := <-done:
		if err != nil {
			return errs.Errorf("%w: jwtverify: fetch the identity provider's keys at %s: %w", jwks.ErrUnavailable, r.endpoint, err)
		}
		return nil
	case <-ctx.Done():
		r.log.DebugContext(ctx, "jwtverify: gave up waiting on the identity provider's keys; the fetch runs on", slog.String("reason", reason))
		return r.gaveUp(ctx)
	}
}

// runFetch is fetchNow's fetch, apart from its caller's context. It gives
// the refetching token back.
func (r *remote) runFetch(ctx context.Context, reason string) error {
	defer func() {
		r.lastRefetch = r.now()
		<-r.refetching
	}()
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jwks.DefaultFetchTimeout)
	defer cancel()
	err := r.ctrl.Refresh(fetchCtx, r.url)
	if err != nil {
		r.failed(err)
		r.log.WarnContext(fetchCtx, "jwtverify: fetching the identity provider's keys failed", slog.String("reason", reason), logsafe.Error("error", err))
	}
	return err
}

// heldAfterRefetch is the set held for a token whose fetch was skipped:
// jwks.ErrUnavailable while the last fetch failed, with none succeeding
// since.
func (r *remote) heldAfterRefetch() (jwk.Set, error) {
	set, err := r.current()
	if err != nil {
		return nil, err
	}
	if fetchErr := r.lastFetchErr(); fetchErr != nil {
		return nil, errs.Errorf("%w: jwtverify: the identity provider's keys at %s could not be fetched again: %w", jwks.ErrUnavailable, r.endpoint, fetchErr)
	}
	return set, nil
}

// gaveUp is the error of a caller whose context ended before the keys it
// waited on were there.
func (r *remote) gaveUp(ctx context.Context) error {
	return errs.Errorf("%w: jwtverify: waiting on the identity provider's keys at %s: %w", jwks.ErrUnavailable, r.endpoint, ctx.Err())
}

// userinfoAuth sends the userinfo of a JWKS URL as Basic auth on each
// request to its host that names no Authorization of its own, as net/http
// does for a URL that carries it, so the URL fetched need not.
type userinfoAuth struct {
	// next sends the request; nil: http.DefaultTransport.
	next http.RoundTripper
	host string
	user *url.Userinfo
}

func (a userinfoAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	next := a.next
	if next == nil {
		next = http.DefaultTransport
	}
	if req.Header.Get("Authorization") != "" || !strings.EqualFold(req.URL.Host, a.host) {
		return next.RoundTrip(req)
	}
	// A RoundTripper must not change the request it is given.
	req = req.Clone(req.Context())
	password, _ := a.user.Password()
	req.SetBasicAuth(a.user.Username(), password)
	return next.RoundTrip(req)
}
