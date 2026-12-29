// A dpop.ReplayCache over Redis. A module of its own so that limes itself
// never resolves a Redis client.
module github.com/oleg-tkachuk/limes/redisreplay

go 1.27.0

toolchain go1.27.5

// The replace builds this module against the limes of the same commit, which
// is what CI tests; a consumer of this module, whose build ignores the
// replace, gets the version required here.
replace github.com/oleg-tkachuk/limes => ../

require (
	github.com/alicebob/miniredis/v2 v2.41.0
	github.com/oleg-tkachuk/limes v0.189.0
	github.com/redis/go-redis/v9 v9.24.1
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/yuin/gopher-lua v1.1.2 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)
