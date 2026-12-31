// Package redisreplay is a dpop.ReplayCache over Redis, for a verifier that
// runs as several replicas: a proof replayed against any of them is refused,
// which an in-process dpop.MemoryReplayCache cannot promise.
//
// It is a module of its own so that limes itself never depends on a Redis
// client.
//
// # Layout
//
// Each holder has one sorted set, KeyPrefix followed by the holder, whose
// members are the proof ids recorded against it and whose scores are when
// they lapse. One call touches that one key, in one script, so a call is
// atomic and the cache works unchanged on Redis Cluster.
//
// Ids are remembered per holder, not across holders, as dpop.ReplayCache
// allows. That loses nothing: a resource request's proof names the access
// token it was made for (its `ath`), and dpop.Verifier.Check refuses it with
// any other token before the cache is asked, so a captured proof cannot
// reach the cache under another holder. A token request's proof names no
// token, so one captured and replayed by another client is accepted here,
// where dpop.MemoryReplayCache would refuse it; the token issued for it is
// bound to the proof's key, which that client cannot prove it holds.
//
// # Retries
//
// A client that loses Redis's reply, to a dropped connection or a timeout,
// sends the script again, as go-redis does by default (Options.MaxRetries).
// Each call sends an id of its own, kept beside the proof's for as long, so
// the second run knows the proof id for the one it recorded itself and
// answers new again, not a replay. A proof sent twice is two calls, and the
// second is a replay.
//
// # Clocks
//
// What is live is decided by Config.Now, the verifier's clock, which every
// call sends to the script. Redis's own clock only runs the key's TTL, a
// duration that collects a holder gone quiet; a server clock that runs fast
// or slow by a constant offset cannot drop a live id. Redis stores that TTL
// as an instant on its own clock, though, so a step of the server's clock
// forward expires the key, and its live ids, early: keep the Redis servers
// on NTP, which slews rather than steps, as the verifiers.
//
// The verifiers' clocks must agree to within dpop.ReplayClockSkew. An id is
// kept until ReplayClockSkew past the last instant a verifier accepts its
// proof, and each call drops the ids that have lapsed by its own clock: a
// replica running further ahead than that drops an id while a replica behind
// it still accepts the proof, which can then be replayed there. Keep the
// replicas on NTP.
//
// # Memory
//
// EntriesPerHolder bounds each holder, and so its rate: an id is kept until
// its dpop.ReplayEntry.ExpiresAt, at least the window plus
// dpop.ReplayClockSkew past its check however early the proof is dated, so
// one holder passes at most EntriesPerHolder proofs over the window plus
// dpop.ReplayClockSkew — with the defaults 1,000 per 65 s, about 15 a
// second. Each id is kept with its call's, 27 bytes more, which the bound
// does not count. Past the bound Seen returns dpop.ErrReplayQuota and logs the
// holder at WARN.
// Nothing bounds the holders. Bound the whole cache with Redis's maxmemory
// and the noeviction policy: past it a write fails, Seen returns the error
// and the proof is refused. An eviction policy would forget live ids, and a
// forgotten id can be replayed.
//
// # Deadlines
//
// go-redis leaves a caller's deadline out of its socket reads and writes
// unless Options.ContextTimeoutEnabled is set: over a Redis that hangs, Seen
// then returns after Options.ReadTimeout, however short its context, and with
// no deadline only once every retry has timed out. Set ContextTimeoutEnabled
// on the client, and keep ReadTimeout and MaxRetries to what a request can
// wait.
//
// # Failover
//
// Redis replicates asynchronously, so ids a primary acknowledged and lost
// before a replica had them are forgotten when the replica takes over: a
// proof recorded there can be replayed once, inside its window. Keep
// dpop.VerifierConfig.Window short, or require server nonces
// (dpop.VerifierConfig.Nonces), where that matters.
package redisreplay

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/oleg-tkachuk/limes"
	"github.com/oleg-tkachuk/limes/dpop"

	"github.com/oleg-tkachuk/limes/internal/errs"
	"github.com/oleg-tkachuk/limes/internal/logsafe"
)

// DefaultKeyPrefix starts every key the cache writes when Config names no
// KeyPrefix.
const DefaultKeyPrefix = "limes:dpop:replay:"

// Config configures a Cache.
type Config struct {
	// Client runs the cache's script: a *redis.Client, *redis.ClusterClient,
	// *redis.Ring or any redis.UniversalClient. Required.
	Client redis.Scripter
	// KeyPrefix starts every key the cache writes. Zero: DefaultKeyPrefix.
	KeyPrefix string
	// EntriesPerHolder bounds the live proof ids of one holder. Zero:
	// dpop.DefaultReplayEntriesPerHolder.
	EntriesPerHolder int
	// Now is the clock. Nil: time.Now.
	Now func() time.Time
	// Logger logs each id refused because its holder's share is full, at
	// WARN, and a script answer the cache does not know, at ERROR. Nil:
	// slog.Default().
	Logger *slog.Logger
}

// Cache is a dpop.ReplayCache over Redis. It is safe for concurrent use.
type Cache struct {
	client redis.Scripter
	prefix string
	share  int
	now    func() time.Time
	log    *slog.Logger
}

var _ dpop.ReplayCache = (*Cache)(nil)

// errNoClient is a Config with no Client.
var errNoClient = fmt.Errorf("%w: redisreplay: Config.Client required", errs.ErrInvalidConfig)

// New builds a Cache, refusing a Config with no Client, a nil pointer in one
// among them, or a negative share.
func New(cfg Config) (*Cache, error) {
	if v := reflect.ValueOf(cfg.Client); !v.IsValid() || v.Kind() == reflect.Pointer && v.IsNil() {
		return nil, errNoClient
	}
	if cfg.EntriesPerHolder < 0 {
		return nil, fmt.Errorf("%w: redisreplay: replay cache share of one holder %d is negative", errs.ErrInvalidConfig, cfg.EntriesPerHolder)
	}
	if cfg.KeyPrefix == "" {
		cfg.KeyPrefix = DefaultKeyPrefix
	}
	if cfg.EntriesPerHolder == 0 {
		cfg.EntriesPerHolder = dpop.DefaultReplayEntriesPerHolder
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Cache{client: cfg.Client, prefix: cfg.KeyPrefix, share: cfg.EntriesPerHolder, now: cfg.Now, log: cfg.Logger}, nil
}

//go:embed seen.lua
var seenSource string

// seenScript is seen.lua, run by its digest and loaded on the first miss.
var seenScript = redis.NewScript(seenSource)

// What seen.lua returns.
const (
	// seenNew is an id it recorded.
	seenNew = 0
	// seenReplay is an id already recorded.
	seenReplay = 1
	// seenQuota is an id refused because its holder's share is full.
	seenQuota = 2
)

// The attributes of the cache's log lines.
const (
	logKeyHolder = "holder"
	logKeyShare  = "share"
	logKeyAnswer = "answer"
)

// Seen implements dpop.ReplayCache. A holder past its share is refused with
// dpop.ErrReplayQuota, and logged at WARN, rather than accepted unrecorded; a
// Redis that cannot answer now — out of reach, too slow, loading, failing
// over, out of memory — is limes.ErrStoreUnavailable wrapping the client's
// error, and dpop.Verifier.Verify fails with it: an outage, not a refused
// proof. An error of the caller's own context, and one that no retry
// passes, such as a command the user may not run, is returned under no
// limes sentinel.
func (c *Cache) Seen(ctx context.Context, e dpop.ReplayEntry) (bool, error) {
	now := c.now()
	got, err := seenScript.Run(ctx, c.client,
		[]string{c.key(e.Holder)},
		member(e.JKT, e.JTI), now.UnixMilli(), ceilMilli(e.ExpiresAt), c.share, callPrefix+rand.Text(),
	).Int64()
	if err != nil {
		return false, failure(ctx, err)
	}
	switch got {
	case seenNew:
		return false, nil
	case seenReplay:
		return true, nil
	case seenQuota:
		c.log.WarnContext(ctx, "redisreplay: replay cache refused a proof: its holder is past its share",
			logsafe.String(logKeyHolder, e.Holder), slog.Int(logKeyShare, c.share))
		return false, fmt.Errorf("%w: redisreplay: holder %q has %d live proof ids", dpop.ErrReplayQuota, e.Holder, c.share)
	default:
		c.log.ErrorContext(ctx, "redisreplay: the script answered a value it never returns",
			logsafe.String(logKeyHolder, e.Holder), slog.Int64(logKeyAnswer, got))
		return false, errs.Broken("redisreplay: the script answered %d", got)
	}
}

// failure is err, the client's, as Seen returns it.
func failure(ctx context.Context, err error) error {
	if ctx.Err() == nil && transient(err) {
		return errs.Errorf("%w: redisreplay: record proof id: %w", limes.ErrStoreUnavailable, err)
	}
	return fmt.Errorf("redisreplay: record proof id: %w", err)
}

// transient reports whether err may pass on its own: Redis never answered,
// or answered that it cannot serve the command now.
func transient(err error) bool {
	if answered := redis.Error(nil); !errors.As(err, &answered) {
		return true
	}
	for _, is := range []func(error) bool{
		redis.IsLoadingError, redis.IsReadOnlyError, redis.IsClusterDownError, redis.IsTryAgainError,
		redis.IsMasterDownError, redis.IsMaxClientsError, redis.IsOOMError, redis.IsNoReplicasError,
	} {
		if is(err) {
			return true
		}
	}
	return false
}

// key is the sorted set holding holder's proof ids.
func (c *Cache) key(holder string) string { return c.prefix + holder }

// callPrefix starts the member a call sends for itself, which a proof id's
// member, starting with a digit, never spells.
const callPrefix = "c"

// memberLengthSep ends the length of the thumbprint that starts a member.
const memberLengthSep = ":"

// member is the one string that names id jti of key jkt. The thumbprint's
// length comes first, so no pair of a thumbprint and an id spells another:
// a separator alone could appear in either.
func member(jkt, jti string) string {
	return strconv.Itoa(len(jkt)) + memberLengthSep + jkt + jti
}

// ceilMilli is t in Unix milliseconds, rounded up: an id is remembered for
// at least as long as it was asked to be, never a fraction less.
func ceilMilli(t time.Time) int64 {
	ms := t.UnixMilli()
	if t.Sub(time.UnixMilli(ms)) > 0 {
		ms++
	}
	return ms
}
