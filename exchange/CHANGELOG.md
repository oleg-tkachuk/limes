# Changelog

Every release of the exchange module, newest first, from its release notes. Written by the release pull request before each release is tagged (.github/ci/release-plan.ts); not edited by hand.

## [0.31.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.31.1...exchange%2Fv0.31.2) (2026-12-31)

### Bug Fixes

* **deps:** update module github.com/lestrrat-go/jwx/v4 to v4.9.1 ([f7c844b](https://github.com/oleg-tkachuk/limes/commit/f7c844bdaa4bee598307e747466d1f6e583b7978))
* **deps:** update module github.com/lestrrat-go/jwx/v4 to v4.9.1 ([#1211](https://github.com/oleg-tkachuk/limes/issues/1211)) ([663c631](https://github.com/oleg-tkachuk/limes/commit/663c631ded22f0055676fe641536a46805ead9fe))

### Dependencies

* require limes v0.190.3

## [0.31.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.31.0...exchange%2Fv0.31.1) (2026-12-30)

### Bug Fixes

* **deps:** update go dependencies ([027fa7e](https://github.com/oleg-tkachuk/limes/commit/027fa7e746746dddb604fbc758b8dc69fc3dae17))
* **deps:** update go dependencies ([#1202](https://github.com/oleg-tkachuk/limes/issues/1202)) ([a8e551a](https://github.com/oleg-tkachuk/limes/commit/a8e551adc51bc950798851e9b4e487730bc6a6a5))

### Dependencies

* require limes v0.190.2

## [0.31.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.30.0...exchange%2Fv0.31.0) (2026-12-29)

### ⚠ BREAKING CHANGES

* **exchange:** Exchanger.Exchange refuses, with ErrInvalidGrant, a subject
  token whose capability allows more than the policy grants this exchange, or
  is another holder's than the policy names.

### Bug Fixes

* **exchange:** hold a reissued capability to the policy's decision ([4164013](https://github.com/oleg-tkachuk/limes/commit/4164013180bce9b40c6d6792c7c22dd97f859b4b))

## [0.30.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.29.0...exchange%2Fv0.30.0) (2026-12-29)

### ⚠ BREAKING CHANGES

* **exchange:** the 503 for limes.ErrOutcomeUnknown carries no
  Retry-After, and Error.RetryAfter is zero.

### Bug Fixes

* **exchange:** send no Retry-After for an unknown outcome ([acd0c1e](https://github.com/oleg-tkachuk/limes/commit/acd0c1ed3a57a133ae5c7f28953dd709dd52ed21))

### Dependencies

* require limes v0.190.0

## [0.29.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.8...exchange%2Fv0.29.0) (2026-12-29)

### ⚠ BREAKING CHANGES

* **exchange:** an outage is answered 503 temporarily_unavailable, not
  500 server_error. ParseErrorResponse reads temporarily_unavailable at a
  status other than 429 as ErrTemporarilyUnavailable, not
  dpop.ErrReplayQuota.

### Features

* **exchange:** answer an outage 503 and configure remote keys ([ca39b76](https://github.com/oleg-tkachuk/limes/commit/ca39b76fb25d06cf3672cefadaff82d99fd8e969))

### Dependencies

* require limes v0.189.0

## [0.28.8](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.7...exchange%2Fv0.28.8) (2026-12-26)

### Bug Fixes

* **deps:** update module github.com/lestrrat-go/jwx/v4 to v4.8.0 ([c3d41d8](https://github.com/oleg-tkachuk/limes/commit/c3d41d8a61780980f3975709c55089e2a5effa25))
* **deps:** update module github.com/lestrrat-go/jwx/v4 to v4.8.0 ([#1177](https://github.com/oleg-tkachuk/limes/issues/1177)) ([f2e6323](https://github.com/oleg-tkachuk/limes/commit/f2e63233c27a5a17f7f30587638929fd8feb56ca))

### Dependencies

* require limes v0.188.5

## [0.28.7](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.6...exchange%2Fv0.28.7) (2026-12-24)

### Bug Fixes

* **deps:** update go dependencies ([3be6086](https://github.com/oleg-tkachuk/limes/commit/3be6086c05d5fb77b9bc9e9893844985edf6b126))

### Dependencies

* require limes v0.188.4

## [0.28.6](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.5...exchange%2Fv0.28.6) (2026-12-24)

### Bug Fixes

* **deps:** update go dependencies ([b864802](https://github.com/oleg-tkachuk/limes/commit/b864802aeeb273bd3ae7e20bcba0a4b2db159c30))

### Dependencies

* require limes v0.188.3

## [0.28.5](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.4...exchange%2Fv0.28.5) (2026-12-23)

### Dependencies

* require limes v0.188.1

## [0.28.4](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.3...exchange%2Fv0.28.4) (2026-12-14)

### Dependencies

* require limes v0.188.0

## [0.28.3](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.2...exchange%2Fv0.28.3) (2026-11-30)

### Bug Fixes

* **exchange:** refuse "none" in any case among the metadata's signing algorithms ([08d221a](https://github.com/oleg-tkachuk/limes/commit/08d221afbd41c457e4d65d70994f4ad19cc4fe6c))
* **jwtverify:** refuse a sid of white space alone ([e151e0f](https://github.com/oleg-tkachuk/limes/commit/e151e0fff12596157177f6000c0f24efb9577174))

## [0.28.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.1...exchange%2Fv0.28.2) (2026-11-30)

### Bug Fixes

* **clientauth:** refuse a duplicate algorithm or an overflowing MaxAge ([bbbdbe4](https://github.com/oleg-tkachuk/limes/commit/bbbdbe47d4a173551435b226270a8596bf75f563))
* **exchange:** compare token times to the instant, not jwx's global truncation ([4c7ead2](https://github.com/oleg-tkachuk/limes/commit/4c7ead2fcc6a7720c66c69409e702ac75d786ae9))

## [0.28.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.28.0...exchange%2Fv0.28.1) (2026-11-30)

### Bug Fixes

* **exchange:** hold a client assertion's jti past its last accepted instant ([5b2f69d](https://github.com/oleg-tkachuk/limes/commit/5b2f69de104d0df7fffc18860c136a64094e4692))

## [0.28.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.27.0...exchange%2Fv0.28.0) (2026-11-30)

### Features

* **exchange:** ask a client past its replay share to retry later ([771fde9](https://github.com/oleg-tkachuk/limes/commit/771fde92d6ecf400f0f7270fc42641339840eb89))
* **exchange:** authenticate clients by private_key_jwt ([fa24783](https://github.com/oleg-tkachuk/limes/commit/fa24783a56da4b3f2f48737e32b786e6ff9ff962))

## [0.27.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.26.1...exchange%2Fv0.27.0) (2026-11-15)

### ⚠ BREAKING CHANGES

* **exchange:** jwtverify.Verifier refuses a subject token whose sub, jti or client id claim is white space alone as exchange.ErrInvalidGrant.

### Bug Fixes

* **exchange:** refuse a JSON-serialized subject token as not a compact JWS ([a6bbe31](https://github.com/oleg-tkachuk/limes/commit/a6bbe314ec0c251fef632de808f789ea23b0fff2))
* **exchange:** refuse a subject token whose sub, jti or client id is blank ([c914390](https://github.com/oleg-tkachuk/limes/commit/c914390c8e1deec9c502c06e2febdb75c7b12e3b))

## [0.26.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.26.0...exchange%2Fv0.26.1) (2026-11-15)

### Bug Fixes

* **exchange:** keep a client's replay share apart from a capability's ([9f6c77b](https://github.com/oleg-tkachuk/limes/commit/9f6c77b11af4d8f60504eedf539d29e8c569c88e))

## [0.26.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.25.5...exchange%2Fv0.26.0) (2026-11-14)

### ⚠ BREAKING CHANGES

* **exchange:** a subject token with a null or empty sub or jti, or a
  payload that is not a JSON object, is exchange.ErrInvalidGrant.

### Bug Fixes

* **exchange:** refuse a subject token naming no one or carrying a nested JWS ([362bbeb](https://github.com/oleg-tkachuk/limes/commit/362bbeba4d201978fe062e2541dceae1f10152cc))

### Dependencies

* require limes v0.186.0

## [0.25.5](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.25.4...exchange%2Fv0.25.5) (2026-11-14)

### Bug Fixes

* **exchange:** give a subject's registered claims as Go values again ([9e633bf](https://github.com/oleg-tkachuk/limes/commit/9e633bf97acfcb4703ff328dac79e36a30489ac2))

## [0.25.4](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.25.3...exchange%2Fv0.25.4) (2026-11-13)

### Dependencies

* **exchange:** bump jwx v3.4.0 → v4.6.0 ([73d5127](https://github.com/oleg-tkachuk/limes/commit/73d5127eff8df729fa520da5fb62d87ed70af2bd))

## [0.25.3](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.25.2...exchange%2Fv0.25.3) (2026-11-13)

### Dependencies

* require limes v0.185.0

## [0.25.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.25.1...exchange%2Fv0.25.2) (2026-11-13)

### Dependencies

* require limes v0.184.0

## [0.25.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.25.0...exchange%2Fv0.25.1) (2026-11-13)

### Bug Fixes

* **exchange:** let a token's jwks fetch run on when its caller gives up ([7f7aede](https://github.com/oleg-tkachuk/limes/commit/7f7aede6855bf81f464fe454a03783e25c3c94c8))

## [0.25.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.24.2...exchange%2Fv0.25.0) (2026-11-12)

### ⚠ BREAKING CHANGES

* **exchange:** a scope parameter holding a byte outside NQCHAR, or a delimiter other than a space, is invalid_scope.
* **exchange:** RemoteKeys refuses a key set document past jwks.DefaultMaxDocumentBytes.

### Bug Fixes

* **exchange:** cap the jwks document and let a cancelled fetch hold off none ([0238039](https://github.com/oleg-tkachuk/limes/commit/02380399e021037118c3442893cede9190a3d142))
* **exchange:** check the client's audiences before the revocation lookup ([151c445](https://github.com/oleg-tkachuk/limes/commit/151c445ff343eb1e67431b60a8362e0976f5a412))
* **exchange:** read the scope parameter as RFC 6749 splits it ([a1e59ff](https://github.com/oleg-tkachuk/limes/commit/a1e59ffaf3811cd8040e0b1303e62d8b136bef13))

### Dependencies

* require limes v0.180.0

## [0.24.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.24.1...exchange%2Fv0.24.2) (2026-11-12)

### Bug Fixes

* **exchange:** answer a narrowing of a parent too deep as invalid_grant ([4472d5e](https://github.com/oleg-tkachuk/limes/commit/4472d5e9d41b46be23117ecd3050bf2a3e8b0bc0))
* **exchange:** keep the jwks url password out of fetch errors ([6daf38b](https://github.com/oleg-tkachuk/limes/commit/6daf38b71a5ad021761c4ef56183bf458ecbf962))

### Dependencies

* require limes v0.179.0

## [0.24.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.24.0...exchange%2Fv0.24.1) (2026-11-12)

### Bug Fixes

* **exchange:** answer an unknown kid as unavailable while the key set cannot be fetched ([83dd991](https://github.com/oleg-tkachuk/limes/commit/83dd9911377359d35cf5d35860c9f7937bbf7eb5))

### Dependencies

* require limes v0.177.1

## [0.24.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.23.0...exchange%2Fv0.24.0) (2026-11-10)

### ⚠ BREAKING CHANGES

* **core:** requests carrying a NUL or invalid UTF-8 are refused, and a token whose subject holds a NUL no longer verifies (docs/migration.md).

### Features

* **exchange:** read a token endpoint's error response as its sentinel ([520a2e7](https://github.com/oleg-tkachuk/limes/commit/520a2e73ace6d29c586e5669ce5cfa2ab5d4b11a))

### Bug Fixes

* **core:** refuse text no store can keep ([97bc2be](https://github.com/oleg-tkachuk/limes/commit/97bc2be1a7d448648f5e15c5e2b5d777c2d5c364))
* **jwks:** keep the password out of a refused keys URL ([22eb255](https://github.com/oleg-tkachuk/limes/commit/22eb255a4eaa8591822a9bdfd09b4bf5987ba5cc))

### Dependencies

* require limes v0.175.0

## [0.23.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.22.1...exchange%2Fv0.23.0) (2026-11-08)

### ⚠ BREAKING CHANGES

* **exchange:** refuse a resource that is no absolute uri in exchange and narrow

### Bug Fixes

* **exchange:** refuse a resource that is no absolute uri in exchange and narrow ([39b8cb8](https://github.com/oleg-tkachuk/limes/commit/39b8cb84edebfc5715a79425718de1ed66f1459f))

## [0.22.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.22.0...exchange%2Fv0.22.1) (2026-11-08)

### Dependencies

* require limes v0.172.0

## [0.22.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.21.0...exchange%2Fv0.22.0) (2026-11-08)

### ⚠ BREAKING CHANGES

* **exchange:** fetch an identity provider's keys only over https
* **exchange:** return jwtverify.DefaultAlgorithms as a fresh copy

### Bug Fixes

* **exchange:** fetch an identity provider's keys only over https ([8f010d2](https://github.com/oleg-tkachuk/limes/commit/8f010d2b94fe72ee5fec4ab87be12602be2885db))

### Code Refactoring

* **exchange:** return jwtverify.DefaultAlgorithms as a fresh copy ([48222ef](https://github.com/oleg-tkachuk/limes/commit/48222ef74ae755523abb1652cbacab82c972a907))

### Defaults

* removed: `jwtverify.DefaultAlgorithms`
* changed: `jwtverify.Config.Algorithms` — `DefaultAlgorithms` → `DefaultAlgorithms()`

## [0.21.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.20.0...exchange%2Fv0.21.0) (2026-11-06)

### ⚠ BREAKING CHANGES

* **exchange:** grant no scope when a policy names none

### Bug Fixes

* **exchange:** grant no scope when a policy names none ([3c2da18](https://github.com/oleg-tkachuk/limes/commit/3c2da18b185c8eef753f3d956c88183a5e4c7169))

### Dependencies

* require limes v0.170.0

## [0.20.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.19.0...exchange%2Fv0.20.0) (2026-11-06)

### ⚠ BREAKING CHANGES

* **exchange:** allow jwtverify the clock skew limes allows
* **exchange:** answer the scopes the policy granted
* **exchange:** bound jwtverify's stale keys and fetch an unknown kid
* **exchange:** close token introspection by default
* **exchange:** give a capability the issuer's default lifetime

### Bug Fixes

* **exchange:** allow jwtverify the clock skew limes allows ([da68168](https://github.com/oleg-tkachuk/limes/commit/da6816808384afee032ecd87519d8c2748a0f2a9))
* **exchange:** answer the scopes the policy granted ([6f26454](https://github.com/oleg-tkachuk/limes/commit/6f264548e3d73d98e36219843ad76863da1e671b))
* **exchange:** bound jwtverify's stale keys and fetch an unknown kid ([ee85369](https://github.com/oleg-tkachuk/limes/commit/ee853695cb6c63ebf9c42eefb63963319ad6fe54))
* **exchange:** close token introspection by default ([d6cf734](https://github.com/oleg-tkachuk/limes/commit/d6cf7341eb6d6767cdea172ce6b1c609faecd20d))
* **exchange:** give a capability the issuer's default lifetime ([bd36cf0](https://github.com/oleg-tkachuk/limes/commit/bd36cf0058b1855b6201dae2b69ddc906e0a1826))

### Defaults

* removed: `exchange.DefaultTTL`
* changed: `exchange.IntrospectionConfig.Audiences` — none → required
* changed: `jwtverify.Config.ClockSkew` — none → `limes.DefaultLeeway`

### Dependencies

* require limes v0.169.0

## [0.19.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.18.0...exchange%2Fv0.19.0) (2026-11-06)

### ⚠ BREAKING CHANGES

* **exchange:** answer a client past its replay share with 429

### Features

* **exchange:** answer a client past its replay share with 429 ([9e55be4](https://github.com/oleg-tkachuk/limes/commit/9e55be466cb69249a165cfef844cedec29e97154))

### Dependencies

* require limes v0.168.0

## [0.18.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.17.0...exchange%2Fv0.18.0) (2026-11-06)

### ⚠ BREAKING CHANGES

* **exchange:** carry each code's answer and wrap server failures

### Features

* **exchange:** record the subject token's issuer beside the capability ([25d2bcc](https://github.com/oleg-tkachuk/limes/commit/25d2bcc6b2cbc2c877f0fe23fd749fb3217f3794))

### Bug Fixes

* **exchange:** carry each code's answer and wrap server failures ([cebfc9b](https://github.com/oleg-tkachuk/limes/commit/cebfc9b3c4bd7aa37bfc6fe674c8885aa9293930))

### Dependencies

* require limes v0.167.0

## [0.17.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.16.2...exchange%2Fv0.17.0) (2026-11-05)

### ⚠ BREAKING CHANGES

* **exchange:** name no jwx type in jwtverify's key API

### Features

* **exchange:** name no jwx type in jwtverify's key API ([3de087a](https://github.com/oleg-tkachuk/limes/commit/3de087adede829c65042806ceff3bc77e780191c))

## [0.16.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.16.1...exchange%2Fv0.16.2) (2026-11-04)

### Dependencies

* require limes v0.164.0

## [0.16.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.16.0...exchange%2Fv0.16.1) (2026-11-03)

### Dependencies

* require limes v0.158.0

## [0.16.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.19...exchange%2Fv0.16.0) (2026-11-03)

### ⚠ BREAKING CHANGES

* **exchange:** limes.CodeOf, CategoryOf and ProblemOf answer an
  exchange's error by its own code, ahead of a limes error it wraps.

### Features

* **exchange:** name each sentinel's limes code ([78171aa](https://github.com/oleg-tkachuk/limes/commit/78171aac2952f7c413e23adce64c0b59e2b0b22f))

### Dependencies

* require limes v0.157.0

## [0.15.19](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.18...exchange%2Fv0.15.19) (2026-11-03)

### Dependencies

* require limes v0.156.0

## [0.15.18](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.17...exchange%2Fv0.15.18) (2026-11-03)

### Dependencies

* require limes v0.155.0

## [0.15.17](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.16...exchange%2Fv0.15.17) (2026-11-03)

### Dependencies

* require limes v0.154.0

## [0.15.16](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.15...exchange%2Fv0.15.16) (2026-11-02)

### Dependencies

* require limes v0.153.0

## [0.15.15](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.14...exchange%2Fv0.15.15) (2026-11-02)

### Dependencies

* require limes v0.152.0

## [0.15.14](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.13...exchange%2Fv0.15.14) (2026-11-02)

### Dependencies

* require limes v0.151.0

## [0.15.13](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.12...exchange%2Fv0.15.13) (2026-11-02)

### Dependencies

* require limes v0.150.0

## [0.15.12](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.11...exchange%2Fv0.15.12) (2026-11-02)

### Dependencies

* require limes v0.149.0

## [0.15.11](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.10...exchange%2Fv0.15.11) (2026-11-02)

### Dependencies

* require limes v0.148.4

## [0.15.10](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.9...exchange%2Fv0.15.10) (2026-11-01)

### Dependencies

* require limes v0.148.3

## [0.15.9](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.8...exchange%2Fv0.15.9) (2026-11-01)

### Dependencies

* require limes v0.148.2

## [0.15.8](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.7...exchange%2Fv0.15.8) (2026-11-01)

### Dependencies

* require limes v0.148.1

## [0.15.7](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.6...exchange%2Fv0.15.7) (2026-11-01)

### Bug Fixes

* **exchange:** refuse a subject token whose capability was purged ([fe81dc3](https://github.com/oleg-tkachuk/limes/commit/fe81dc3b4d476f2fed5c66970509123048c901bb))

### Dependencies

* require limes v0.148.0

## [0.15.6](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.5...exchange%2Fv0.15.6) (2026-11-01)

### Dependencies

* require limes v0.147.0

## [0.15.5](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.4...exchange%2Fv0.15.5) (2026-11-01)

### Dependencies

* require limes v0.146.0

## [0.15.4](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.3...exchange%2Fv0.15.4) (2026-11-01)

### Bug Fixes

* **ci:** keep one blank line between changelog entries ([2731a80](https://github.com/oleg-tkachuk/limes/commit/2731a809301ea41dfa670e5db138a93b01488c13))

### Dependencies

* require limes v0.145.0

## [0.15.3](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.2...exchange%2Fv0.15.3) (2026-10-31)

### Dependencies

* require limes v0.144.0

## [0.15.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.1...exchange%2Fv0.15.2) (2026-10-31)

### Dependencies

* **nested:** require limes v0.143.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([d5ea9e8](https://github.com/oleg-tkachuk/limes/commit/d5ea9e8020b4e8fabdcd05828fca8d62e416d349))

## [0.15.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.15.0...exchange%2Fv0.15.1) (2026-10-31)

### Dependencies

* **nested:** require limes v0.142.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([0f40a43](https://github.com/oleg-tkachuk/limes/commit/0f40a43e956e53350e48a54252f842f8f4251f44))

## [0.15.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.14.4...exchange%2Fv0.15.0) (2026-10-31)

### Features

* **exchange:** tell the client its token was exchanged already ([20365d3](https://github.com/oleg-tkachuk/limes/commit/20365d3d9994f0217a99c62e48332ad4775beea4))

## [0.14.4](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.14.3...exchange%2Fv0.14.4) (2026-10-30)

### Dependencies

* **nested:** require limes v0.141.1 in redisreplay, pgstore, otelmetric, exchange and biscuit ([9c8bb9c](https://github.com/oleg-tkachuk/limes/commit/9c8bb9c8362dca5ae232b11bb8780d42934f0a5f))

## [0.14.3](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.14.2...exchange%2Fv0.14.3) (2026-10-30)

### Dependencies

* **nested:** require limes v0.141.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([12e7580](https://github.com/oleg-tkachuk/limes/commit/12e75800dd62f8ea793bd9a7c6b3ea3c790367d9))

## [0.14.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.14.1...exchange%2Fv0.14.2) (2026-10-30)

### Dependencies

* **nested:** require limes v0.140.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([970e6a6](https://github.com/oleg-tkachuk/limes/commit/970e6a602e8e608b0ea377ce6da8be4ea4b2c223))

## [0.14.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.14.0...exchange%2Fv0.14.1) (2026-10-29)

### Bug Fixes

* **exchange:** build wrapped error text with errs.Errorf ([1938d77](https://github.com/oleg-tkachuk/limes/commit/1938d777a96eb618e9dea9d733b5667e7f677bb8))

### Dependencies

* **nested:** require limes v0.139.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([54109c4](https://github.com/oleg-tkachuk/limes/commit/54109c4018282ced403f4f4a0706ab07d648e4e1))

## [0.14.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.13.0...exchange%2Fv0.14.0) (2026-10-29)

### Features

* **exchange:** give every error a code ([9ea265e](https://github.com/oleg-tkachuk/limes/commit/9ea265e09afdc9f11bd7f167298b4a02ea5ebf09))

### Dependencies

* **nested:** require limes v0.138.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([ee2c884](https://github.com/oleg-tkachuk/limes/commit/ee2c8849e451c1141db9eab4ef2aebad879ed021))

## [0.13.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.12.0...exchange%2Fv0.13.0) (2026-10-29)

### Features

* **exchange:** answer an in-process exchange's errors as the token endpoint does ([7f3b47e](https://github.com/oleg-tkachuk/limes/commit/7f3b47e118eee166a8a877fdf16b1971d5a3a01c))

### Dependencies

* **nested:** require limes v0.137.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([fda9bc1](https://github.com/oleg-tkachuk/limes/commit/fda9bc1252d26c8f6693373b2cde5c279b5f8bcf))

## [0.12.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.11.0...exchange%2Fv0.12.0) (2026-10-29)

### Features

* **exchange:** record the subject token's session with its capability ([ee126c9](https://github.com/oleg-tkachuk/limes/commit/ee126c9d08d0361cfc589dde209cb8b512836684))

### Dependencies

* **nested:** require limes v0.136.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([62f5fa7](https://github.com/oleg-tkachuk/limes/commit/62f5fa782dea695e1091522eea0f6be92993105c))

## [0.11.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.10.1...exchange%2Fv0.11.0) (2026-10-29)

### Features

* **exchange:** issue one capability per subject token on request ([ba82e97](https://github.com/oleg-tkachuk/limes/commit/ba82e972e11ac59e93524f0065c13cd90a13ba97))

### Dependencies

* **nested:** require limes v0.135.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([9afd08b](https://github.com/oleg-tkachuk/limes/commit/9afd08b7ea891b967105f91e1694802c213cd8a6))

## [0.10.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.10.0...exchange%2Fv0.10.1) (2026-10-29)

### Dependencies

* **nested:** require limes v0.134.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([f043a34](https://github.com/oleg-tkachuk/limes/commit/f043a348f3ef97df23b295aeb0e05703fcbf639b))

## [0.10.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.9.2...exchange%2Fv0.10.0) (2026-10-29)

### ⚠ BREAKING CHANGES

* **exchange:** JWTVerifier, JWTVerifierConfig and NewJWTVerifier are
  jwtverify.Verifier, Config and New; KeySource, StaticKeys, CachedKeys,
  DefaultAlgorithms, TypeAccessToken(Media) and ClaimClientID moved with them.

### Features

* **exchange:** move the JWT subject verifier to exchange/jwtverify ([c306566](https://github.com/oleg-tkachuk/limes/commit/c306566aebc143390ce75e241ce5be074a5a2450))

## [0.9.2](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.9.1...exchange%2Fv0.9.2) (2026-10-29)

### Dependencies

* **nested:** require limes v0.133.1 in redisreplay, pgstore, otelmetric, exchange and biscuit ([1f03a8e](https://github.com/oleg-tkachuk/limes/commit/1f03a8e7dfdd589f553b87bb53d0e1b2566c7701))

## [0.9.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.9.0...exchange%2Fv0.9.1) (2026-10-29)

### Dependencies

* **nested:** drop biscuit-go and protobuf from the nested modules' graphs ([570efde](https://github.com/oleg-tkachuk/limes/commit/570efde387f5daaba18fdd52ec6cdafdbf888f17))
* **nested:** require limes v0.133.0 in redisreplay, pgstore, otelmetric and exchange ([d5373bc](https://github.com/oleg-tkachuk/limes/commit/d5373bc126382d781533d0c9f83fbb2793a9b365))

## [0.9.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.8.1...exchange%2Fv0.9.0) (2026-10-28)

### Features

* **exchange:** answer a server failure in Authenticate as server_error ([028b621](https://github.com/oleg-tkachuk/limes/commit/028b6217b669683e68f57a0c13cda374d85ea6ac))

### Bug Fixes

* **issuer:** refuse a capability no request can use ([363b8b1](https://github.com/oleg-tkachuk/limes/commit/363b8b17e77945520cf17b2ddb6ae069a8c2cad6))

### Dependencies

* **nested:** require limes v0.132.1 in redisreplay, pgstore, otelmetric and exchange ([629ddf8](https://github.com/oleg-tkachuk/limes/commit/629ddf8dad552d2cb97c2d7130d1b35b43866354))

## [0.8.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.8.0...exchange%2Fv0.8.1) (2026-10-28)

### Dependencies

* **nested:** require limes v0.132.0 in redisreplay, pgstore, otelmetric and exchange ([d104778](https://github.com/oleg-tkachuk/limes/commit/d1047787a3f4f763e193a4ad77bad24fc69ab375))

## [0.8.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.7.0...exchange%2Fv0.8.0) (2026-10-28)

### Features

* **exchange:** add the resource metadata URL to a verifier's challenges ([ced9ca0](https://github.com/oleg-tkachuk/limes/commit/ced9ca090af70e7cb1850703aabede5771785441))

### Bug Fixes

* **exchange:** answer the server's failure when no verifier issues the nonce asked for ([51fbccc](https://github.com/oleg-tkachuk/limes/commit/51fbccc3b860fcc0ca3a3ef1a310b6b4667813b5))
* **exchange:** challenge a client refused in the scheme it authenticated with ([684055a](https://github.com/oleg-tkachuk/limes/commit/684055adfb3e788c61f211512be6a26dac1a3948))
* **exchange:** refuse and answer authorization_details and scope as RFC 9396 and RFC 8693 ask ([c6a7527](https://github.com/oleg-tkachuk/limes/commit/c6a752738fed99a09243eae18fb3b1478aaa81da))
* **exchange:** treat an empty parameter as omitted and send Pragma: no-cache ([677178a](https://github.com/oleg-tkachuk/limes/commit/677178a3cbc39520f585646402f83318ba38b973))

## [0.7.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.6.1...exchange%2Fv0.7.0) (2026-10-28)

### Features

* **exchange:** answer an authenticated but unauthorized client as unauthorized_client ([e4d70dd](https://github.com/oleg-tkachuk/limes/commit/e4d70dd0289da307951bba0f66fd0c02ab1fbc8f))

## [0.6.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.6.0...exchange%2Fv0.6.1) (2026-10-28)

### Bug Fixes

* **exchange:** send the capabilities verifier's nonce on use_dpop_nonce ([6cd0213](https://github.com/oleg-tkachuk/limes/commit/6cd0213f448347bb260ebae026af3a8aa899f973))

## [0.6.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.5.1...exchange%2Fv0.6.0) (2026-10-28)

### Features

* **exchange:** limit what a client may learn by introspection to its audiences ([e2b70cd](https://github.com/oleg-tkachuk/limes/commit/e2b70cd41a487c2d93c67a5a9e25330c4de10984))

### Bug Fixes

* **exchange:** answer a nonce asked for by the capabilities' verifier without a DPoP verifier ([2df92a3](https://github.com/oleg-tkachuk/limes/commit/2df92a34fc53e4e431d60b17816ab0f11031fe06))

### Dependencies

* **nested:** require limes v0.131.2 in redisreplay, pgstore, otelmetric and exchange ([216e112](https://github.com/oleg-tkachuk/limes/commit/216e112da792b285bc127de73bc050494c805240))

## [0.5.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.5.0...exchange%2Fv0.5.1) (2026-10-28)

### Bug Fixes

* **exchange:** answer a Biscuit copy's introspection with its own limits ([cc6aa2f](https://github.com/oleg-tkachuk/limes/commit/cc6aa2f99b074903fe0ec6a6df5145ae983dba9a))
* **exchange:** verify a subject token under its header's alg and a key of that kind ([a38843a](https://github.com/oleg-tkachuk/limes/commit/a38843a33bd3bba684e67e8ccb1b8a981ab88371))

### Dependencies

* **nested:** require limes v0.131.1 in redisreplay, pgstore, otelmetric and exchange ([13fde12](https://github.com/oleg-tkachuk/limes/commit/13fde12c521612b0347f6f9e493031824b9370b1))

## [0.5.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.4.0...exchange%2Fv0.5.0) (2026-10-27)

### Features

* **exchange:** name sub and act in introspection, as the token does ([da17f73](https://github.com/oleg-tkachuk/limes/commit/da17f73b9ec901f1c38151caafbfce10c0ec3e5b))

### Dependencies

* **nested:** require limes v0.131.0 in redisreplay, pgstore, otelmetric and exchange ([66075e5](https://github.com/oleg-tkachuk/limes/commit/66075e53b124aaf011f2a9e89a30dadfe95b9f79))

## [0.4.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.3.0...exchange%2Fv0.4.0) (2026-10-27)

### Features

* **exchange:** answer introspection with the caveats as authorization_details ([a007c49](https://github.com/oleg-tkachuk/limes/commit/a007c496b3cd41b590bb53b85c0d03330db80546))

### Dependencies

* **nested:** require limes v0.130.0 in redisreplay, pgstore, otelmetric and exchange ([e5bb6f3](https://github.com/oleg-tkachuk/limes/commit/e5bb6f30613958e3e31da96687713404b19f8164))

## [0.3.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.2.0...exchange%2Fv0.3.0) (2026-10-27)

### Features

* **exchange:** name the subject token's client in the capability ([8f27c9a](https://github.com/oleg-tkachuk/limes/commit/8f27c9abf4c64807eac582351f57b493cd5a4d37))
* **exchange:** serve RFC 7662 token introspection ([ab86948](https://github.com/oleg-tkachuk/limes/commit/ab86948b9e6f6ed0cffcce40a5262c94615070fa))

### Dependencies

* **nested:** require limes v0.128.0 in redisreplay, pgstore, otelmetric and exchange ([aed9664](https://github.com/oleg-tkachuk/limes/commit/aed966419b3fc73000d172ad5cb9002412e52991))
* **nested:** require limes v0.129.0 in redisreplay, pgstore, otelmetric and exchange ([21409b6](https://github.com/oleg-tkachuk/limes/commit/21409b62c3629c3a77063cf71cdc27928dc40541))

## [0.2.0](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.1.1...exchange%2Fv0.2.0) (2026-10-27)

### ⚠ BREAKING CHANGES

* **exchange:** JWTVerifierConfig.Keys is a KeySource; wrap a jwk.Set in
  StaticKeys, or use CachedKeys over a jwk.Cache.

### Features

* **exchange:** add exchangetest, a contract suite for subject verifiers ([c4cf1aa](https://github.com/oleg-tkachuk/limes/commit/c4cf1aa196ee59029d32e4541b2b3f0e1065cc35))
* **exchange:** narrow a capability given as the subject token ([de3e132](https://github.com/oleg-tkachuk/limes/commit/de3e132e622c0b6e4619b91ab43e3d49fb0064ee))
* **exchange:** serve RFC 9728 and RFC 8414 metadata ([f8f07b4](https://github.com/oleg-tkachuk/limes/commit/f8f07b4a65a82f2edaf1d54ab92ad1ea5cb95b9f))
* **exchange:** take the identity provider's keys from a KeySource ([333a1a0](https://github.com/oleg-tkachuk/limes/commit/333a1a0eee18743cac5b50db923c74f5afaf1354))

## [0.1.1](https://github.com/oleg-tkachuk/limes/compare/exchange%2Fv0.1.0...exchange%2Fv0.1.1) (2026-10-27)

### Dependencies

* **nested:** require limes v0.127.0 in redisreplay, pgstore, otelmetric and exchange ([3d8c272](https://github.com/oleg-tkachuk/limes/commit/3d8c2725dcdf02d0a22b63f595bc378946108feb))

## [0.1.0](https://github.com/oleg-tkachuk/limes/releases/tag/exchange/v0.1.0)
