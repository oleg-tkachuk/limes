# Changelog

Every release of the otelmetric module, newest first, from its release notes. Written by the release pull request before each release is tagged (.github/ci/release-plan.ts); not edited by hand.

## [0.23.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.23.3...otelmetric%2Fv0.23.4) (2026-12-24)

### Bug Fixes

* **deps:** update go dependencies ([b864802](https://github.com/oleg-tkachuk/limes/commit/b864802aeeb273bd3ae7e20bcba0a4b2db159c30))

### Dependencies

* require limes v0.188.3

## [0.23.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.23.2...otelmetric%2Fv0.23.3) (2026-12-23)

### Dependencies

* require limes v0.188.1

## [0.23.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.23.1...otelmetric%2Fv0.23.2) (2026-12-14)

### Dependencies

* require limes v0.188.0

## [0.23.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.23.0...otelmetric%2Fv0.23.1) (2026-11-15)

### Bug Fixes

* **otelmetric:** count no replayed refund or reservation ([e930570](https://github.com/oleg-tkachuk/limes/commit/e930570060603c33094ad74b578332a965360810))

## [0.23.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.22.0...otelmetric%2Fv0.23.0) (2026-11-13)

### Features

* **otelmetric:** count a request counter's bumps alone with InstrumentRequests ([767d5e1](https://github.com/oleg-tkachuk/limes/commit/767d5e15558de85b6e6ef980788932a55324e673))

## [0.22.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.21.0...otelmetric%2Fv0.22.0) (2026-11-13)

### Features

* **otelmetric:** forward the bump callback and count no replayed bump ([e4b609d](https://github.com/oleg-tkachuk/limes/commit/e4b609d0fd1f0686ec65666f8e72fa83b7bad1a1))

### Dependencies

* require limes v0.185.0

## [0.21.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.20.2...otelmetric%2Fv0.21.0) (2026-11-12)

### Features

* **otelmetric:** report the revocation cache's unrecorded answers ([5a4d5c0](https://github.com/oleg-tkachuk/limes/commit/5a4d5c0a885cefafe07a74efad353b3317d4b9e6))

### Bug Fixes

* **otelmetric:** label every measurement with the subject's tenant ([f1f1c42](https://github.com/oleg-tkachuk/limes/commit/f1f1c422a2c96acf71e90474b7650ed3c493adf4))

### Dependencies

* require limes v0.178.0

## [0.20.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.20.1...otelmetric%2Fv0.20.2) (2026-11-12)

### Dependencies

* require limes v0.177.1

## [0.20.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.20.0...otelmetric%2Fv0.20.1) (2026-11-09)

### Dependencies

* require limes v0.174.0

## [0.20.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.19.0...otelmetric%2Fv0.20.0) (2026-11-09)

### Features

* **otelmetric:** record the wait for a tenant's aggregate as a histogram ([456b1bc](https://github.com/oleg-tkachuk/limes/commit/456b1bc291958ba0badb1ed4c8c1682e75bbdb29))

### Dependencies

* require limes v0.173.0

## [0.19.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.18.0...otelmetric%2Fv0.19.0) (2026-11-08)

### Features

* **otelmetric:** forward the result of EraseTenantUsage to the caller ([93993a2](https://github.com/oleg-tkachuk/limes/commit/93993a27691342bf9582f877a4174fb294805df3))

### Dependencies

* require limes v0.172.0

## [0.18.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.17.5...otelmetric%2Fv0.18.0) (2026-11-07)

### Features

* **otelmetric:** forward the refund callback to the wrapped store ([5474d2a](https://github.com/oleg-tkachuk/limes/commit/5474d2ae5f1423ef4e951bddf9ba6fd9bded9707))

### Dependencies

* require limes v0.171.0

## [0.17.5](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.17.4...otelmetric%2Fv0.17.5) (2026-11-06)

### Bug Fixes

* **otelmetric:** describe syncs and losses as signals now count them ([f53b413](https://github.com/oleg-tkachuk/limes/commit/f53b413f4041f090fb1ccbb3a8a0ed99a9e30bdb))

### Dependencies

* require limes v0.169.0

## [0.17.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.17.3...otelmetric%2Fv0.17.4) (2026-11-03)

### Dependencies

* require limes v0.156.0

## [0.17.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.17.2...otelmetric%2Fv0.17.3) (2026-11-03)

### Dependencies

* require limes v0.155.0

## [0.17.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.17.1...otelmetric%2Fv0.17.2) (2026-11-03)

### Dependencies

* require limes v0.154.0

## [0.17.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.17.0...otelmetric%2Fv0.17.1) (2026-11-02)

### Dependencies

* require limes v0.153.0

## [0.17.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.16.2...otelmetric%2Fv0.17.0) (2026-11-02)

### Features

* **otelmetric:** forward a store's feature gate ([6a987cc](https://github.com/oleg-tkachuk/limes/commit/6a987cc461495b7fc18be72fe9dea451bd471eff))

### Dependencies

* require limes v0.152.0

## [0.16.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.16.1...otelmetric%2Fv0.16.2) (2026-11-02)

### Dependencies

* require limes v0.151.0

## [0.16.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.16.0...otelmetric%2Fv0.16.1) (2026-11-02)

### Dependencies

* require limes v0.150.0

## [0.16.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.6...otelmetric%2Fv0.16.0) (2026-11-02)

### Features

* **otelmetric:** label a limit's refusal with the ceiling that refused it ([71da15f](https://github.com/oleg-tkachuk/limes/commit/71da15fe06b4a6e47efd661227a37a0130c7743c))

### Dependencies

* require limes v0.149.0

## [0.15.6](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.5...otelmetric%2Fv0.15.6) (2026-11-02)

### Dependencies

* require limes v0.148.4

## [0.15.5](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.4...otelmetric%2Fv0.15.5) (2026-11-01)

### Dependencies

* require limes v0.148.3

## [0.15.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.3...otelmetric%2Fv0.15.4) (2026-11-01)

### Dependencies

* require limes v0.148.2

## [0.15.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.2...otelmetric%2Fv0.15.3) (2026-11-01)

### Dependencies

* require limes v0.148.1

## [0.15.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.1...otelmetric%2Fv0.15.2) (2026-11-01)

### Dependencies

* require limes v0.148.0

## [0.15.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.15.0...otelmetric%2Fv0.15.1) (2026-11-01)

### Dependencies

* require limes v0.147.0

## [0.15.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.14.0...otelmetric%2Fv0.15.0) (2026-11-01)

### Features

* **otelmetric:** report the revocation cache's stale answers ([d2b4bda](https://github.com/oleg-tkachuk/limes/commit/d2b4bdae0d10d696785dbaf4178c307bcaa2e264))

### Dependencies

* require limes v0.146.0

## [0.14.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.13.2...otelmetric%2Fv0.14.0) (2026-11-01)

### Features

* **otelmetric:** forward meter.Leaser ([cc4c35a](https://github.com/oleg-tkachuk/limes/commit/cc4c35aa7606b59692dd0f9ad8481e26e22919f7))

### Bug Fixes

* **ci:** keep one blank line between changelog entries ([2731a80](https://github.com/oleg-tkachuk/limes/commit/2731a809301ea41dfa670e5db138a93b01488c13))

### Dependencies

* require limes v0.145.0

## [0.13.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.13.1...otelmetric%2Fv0.13.2) (2026-10-31)

### Dependencies

* require limes v0.144.0

## [0.13.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.13.0...otelmetric%2Fv0.13.1) (2026-10-31)

### Dependencies

* **nested:** require limes v0.143.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([d5ea9e8](https://github.com/oleg-tkachuk/limes/commit/d5ea9e8020b4e8fabdcd05828fca8d62e416d349))

## [0.13.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.12.1...otelmetric%2Fv0.13.0) (2026-10-31)

### Features

* **otelmetric:** forward TenantReservationLister ([331ee99](https://github.com/oleg-tkachuk/limes/commit/331ee99097e536ec53659daa26af3ffaa3ec0b50))

### Dependencies

* **nested:** require limes v0.142.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([0f40a43](https://github.com/oleg-tkachuk/limes/commit/0f40a43e956e53350e48a54252f842f8f4251f44))

## [0.12.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.12.0...otelmetric%2Fv0.12.1) (2026-10-30)

### Dependencies

* **nested:** require limes v0.141.1 in redisreplay, pgstore, otelmetric, exchange and biscuit ([9c8bb9c](https://github.com/oleg-tkachuk/limes/commit/9c8bb9c8362dca5ae232b11bb8780d42934f0a5f))

## [0.12.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.11.2...otelmetric%2Fv0.12.0) (2026-10-30)

### Features

* **otelmetric:** forward ReleaseMatching ([38a4751](https://github.com/oleg-tkachuk/limes/commit/38a475180c7d9b7f4341eebaf17d5fc253c0d78a))

### Dependencies

* **nested:** require limes v0.141.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([12e7580](https://github.com/oleg-tkachuk/limes/commit/12e75800dd62f8ea793bd9a7c6b3ea3c790367d9))

## [0.11.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.11.1...otelmetric%2Fv0.11.2) (2026-10-30)

### Dependencies

* **nested:** require limes v0.140.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([970e6a6](https://github.com/oleg-tkachuk/limes/commit/970e6a602e8e608b0ea377ce6da8be4ea4b2c223))

## [0.11.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.11.0...otelmetric%2Fv0.11.1) (2026-10-29)

### Dependencies

* **nested:** require limes v0.139.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([54109c4](https://github.com/oleg-tkachuk/limes/commit/54109c4018282ced403f4f4a0706ab07d648e4e1))

## [0.11.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.17...otelmetric%2Fv0.11.0) (2026-10-29)

### Features

* **otelmetric:** give every error a code ([e5010cd](https://github.com/oleg-tkachuk/limes/commit/e5010cd93f005550be9d87cf17de74e29a032950))

## [0.10.17](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.16...otelmetric%2Fv0.10.17) (2026-10-29)

### Dependencies

* **nested:** require limes v0.138.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([ee2c884](https://github.com/oleg-tkachuk/limes/commit/ee2c8849e451c1141db9eab4ef2aebad879ed021))

## [0.10.16](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.15...otelmetric%2Fv0.10.16) (2026-10-29)

### Dependencies

* **nested:** require limes v0.137.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([fda9bc1](https://github.com/oleg-tkachuk/limes/commit/fda9bc1252d26c8f6693373b2cde5c279b5f8bcf))

## [0.10.15](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.14...otelmetric%2Fv0.10.15) (2026-10-29)

### Dependencies

* **nested:** require limes v0.136.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([62f5fa7](https://github.com/oleg-tkachuk/limes/commit/62f5fa782dea695e1091522eea0f6be92993105c))

## [0.10.14](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.13...otelmetric%2Fv0.10.14) (2026-10-29)

### Dependencies

* **nested:** require limes v0.135.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([9afd08b](https://github.com/oleg-tkachuk/limes/commit/9afd08b7ea891b967105f91e1694802c213cd8a6))

## [0.10.13](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.12...otelmetric%2Fv0.10.13) (2026-10-29)

### Dependencies

* **nested:** require limes v0.134.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([f043a34](https://github.com/oleg-tkachuk/limes/commit/f043a348f3ef97df23b295aeb0e05703fcbf639b))

## [0.10.12](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.11...otelmetric%2Fv0.10.12) (2026-10-29)

### Dependencies

* **nested:** require limes v0.133.1 in redisreplay, pgstore, otelmetric, exchange and biscuit ([1f03a8e](https://github.com/oleg-tkachuk/limes/commit/1f03a8e7dfdd589f553b87bb53d0e1b2566c7701))

## [0.10.11](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.10...otelmetric%2Fv0.10.11) (2026-10-29)

### Dependencies

* **nested:** require limes v0.133.0 in redisreplay, pgstore, otelmetric and exchange ([d5373bc](https://github.com/oleg-tkachuk/limes/commit/d5373bc126382d781533d0c9f83fbb2793a9b365))

## [0.10.10](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.9...otelmetric%2Fv0.10.10) (2026-10-29)

### Dependencies

* **nested:** drop biscuit-go and protobuf from the nested modules' graphs ([570efde](https://github.com/oleg-tkachuk/limes/commit/570efde387f5daaba18fdd52ec6cdafdbf888f17))

## [0.10.9](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.8...otelmetric%2Fv0.10.9) (2026-10-28)

### Dependencies

* **nested:** require limes v0.132.1 in redisreplay, pgstore, otelmetric and exchange ([629ddf8](https://github.com/oleg-tkachuk/limes/commit/629ddf8dad552d2cb97c2d7130d1b35b43866354))

## [0.10.8](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.7...otelmetric%2Fv0.10.8) (2026-10-28)

### Dependencies

* **nested:** require limes v0.132.0 in redisreplay, pgstore, otelmetric and exchange ([d104778](https://github.com/oleg-tkachuk/limes/commit/d1047787a3f4f763e193a4ad77bad24fc69ab375))

## [0.10.7](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.6...otelmetric%2Fv0.10.7) (2026-10-28)

### Dependencies

* **nested:** require limes v0.131.2 in redisreplay, pgstore, otelmetric and exchange ([216e112](https://github.com/oleg-tkachuk/limes/commit/216e112da792b285bc127de73bc050494c805240))

## [0.10.6](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.5...otelmetric%2Fv0.10.6) (2026-10-28)

### Dependencies

* **nested:** require limes v0.131.1 in redisreplay, pgstore, otelmetric and exchange ([13fde12](https://github.com/oleg-tkachuk/limes/commit/13fde12c521612b0347f6f9e493031824b9370b1))

## [0.10.5](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.4...otelmetric%2Fv0.10.5) (2026-10-27)

### Dependencies

* **nested:** require limes v0.131.0 in redisreplay, pgstore, otelmetric and exchange ([66075e5](https://github.com/oleg-tkachuk/limes/commit/66075e53b124aaf011f2a9e89a30dadfe95b9f79))

## [0.10.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.3...otelmetric%2Fv0.10.4) (2026-10-27)

### Dependencies

* **nested:** require limes v0.130.0 in redisreplay, pgstore, otelmetric and exchange ([e5bb6f3](https://github.com/oleg-tkachuk/limes/commit/e5bb6f30613958e3e31da96687713404b19f8164))

## [0.10.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.2...otelmetric%2Fv0.10.3) (2026-10-27)

### Dependencies

* **nested:** require limes v0.129.0 in redisreplay, pgstore, otelmetric and exchange ([21409b6](https://github.com/oleg-tkachuk/limes/commit/21409b62c3629c3a77063cf71cdc27928dc40541))

## [0.10.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.1...otelmetric%2Fv0.10.2) (2026-10-27)

### Dependencies

* **nested:** require limes v0.128.0 in redisreplay, pgstore, otelmetric and exchange ([aed9664](https://github.com/oleg-tkachuk/limes/commit/aed966419b3fc73000d172ad5cb9002412e52991))

## [0.10.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.10.0...otelmetric%2Fv0.10.1) (2026-10-27)

### Dependencies

* **nested:** require limes v0.127.0 in redisreplay, pgstore, otelmetric and exchange ([3d8c272](https://github.com/oleg-tkachuk/limes/commit/3d8c2725dcdf02d0a22b63f595bc378946108feb))

## [0.10.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.9.3...otelmetric%2Fv0.10.0) (2026-10-27)

### ⚠ BREAKING CHANGES

* every uuid.UUID in the API is the standard library's,
  where it was github.com/google/uuid's, and the go directive is 1.27.0.

### Code Refactoring

* use the standard library's uuid ([df229dc](https://github.com/oleg-tkachuk/limes/commit/df229dcc24b7c5f2a8a949c11619040f165d84f2))

### Dependencies

* **nested:** require limes v0.126.0 in redisreplay, pgstore and otelmetric ([76e4da9](https://github.com/oleg-tkachuk/limes/commit/76e4da98fd7bab9481656c875f4f37d1a3c62ba9))

## [0.9.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.9.2...otelmetric%2Fv0.9.3) (2026-10-25)

### Dependencies

* **nested:** require limes v0.125.1 in redisreplay, pgstore and otelmetric ([1787c9e](https://github.com/oleg-tkachuk/limes/commit/1787c9ebac5a24a4f7eb9950bacc12ca7ba90321))

## [0.9.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.9.1...otelmetric%2Fv0.9.2) (2026-10-25)

### Dependencies

* **nested:** require limes v0.125.0 in redisreplay, pgstore and otelmetric ([419627b](https://github.com/oleg-tkachuk/limes/commit/419627b723b8fbeaf7b74d9986ca493ed41b5ada))

## [0.9.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.9.0...otelmetric%2Fv0.9.1) (2026-10-25)

### Bug Fixes

* **otelmetric:** describe syncs as the cache becoming synced afresh ([1a63895](https://github.com/oleg-tkachuk/limes/commit/1a63895688dc75605c4b15c0056e20d57f3b47f1))

### Dependencies

* **nested:** require limes v0.124.0 in redisreplay, pgstore and otelmetric ([65a08f7](https://github.com/oleg-tkachuk/limes/commit/65a08f75110e9b564f4f3d1144fe8438f4f5a8c8))

## [0.9.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.8.0...otelmetric%2Fv0.9.0) (2026-10-24)

### ⚠ BREAKING CHANGES

* **otelmetric:** namespace the metering attributes under limes.

### Features

* **otelmetric:** namespace the metering attributes under limes. ([419dbbb](https://github.com/oleg-tkachuk/limes/commit/419dbbb731287c16e14708bb66dab09dac8faa5b))

## [0.8.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.7.0...otelmetric%2Fv0.8.0) (2026-10-24)

### ⚠ BREAKING CHANGES

* **otelmetric:** rename the revocation cache instruments

### Features

* **otelmetric:** rename the revocation cache instruments ([76c7cab](https://github.com/oleg-tkachuk/limes/commit/76c7cab7b4fed90052c751be4429d7ee7b198fbb))

### Bug Fixes

* **otelmetric:** describe the sync counters by RevocationSignal ([9d22bf2](https://github.com/oleg-tkachuk/limes/commit/9d22bf2d37289122018234b5e9557b6fd327b801))

### Dependencies

* **nested:** require limes v0.123.0 in redisreplay, pgstore and otelmetric ([1fd8ec0](https://github.com/oleg-tkachuk/limes/commit/1fd8ec03f49bf5ca86871046b5101cd27784fc0d))

## [0.7.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.6.5...otelmetric%2Fv0.7.0) (2026-10-24)

### ⚠ BREAKING CHANGES

* rename RevocationCacheStats.ClearsRevoked to NarrowClears

### Code Refactoring

* rename RevocationCacheStats.ClearsRevoked to NarrowClears ([f73211c](https://github.com/oleg-tkachuk/limes/commit/f73211c3414b84f271de3d1e8e757a99bfa3c91b))

### Dependencies

* **nested:** require limes v0.121.0 in redisreplay, pgstore and otelmetric ([a6d6a5f](https://github.com/oleg-tkachuk/limes/commit/a6d6a5f608ab522e405499a766b3e328aab1b1e2))
* **nested:** require limes v0.122.0 in redisreplay, pgstore and otelmetric ([aca6cf2](https://github.com/oleg-tkachuk/limes/commit/aca6cf2da604388650c7b8fac15166af5d3158f6))

## [0.6.5](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.6.4...otelmetric%2Fv0.6.5) (2026-10-24)

### Dependencies

* **nested:** require limes v0.120.0 in redisreplay, pgstore and otelmetric ([afe2c54](https://github.com/oleg-tkachuk/limes/commit/afe2c541c0ea3613de7147177365ccfa1591d7e6))

## [0.6.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.6.3...otelmetric%2Fv0.6.4) (2026-10-24)

### Dependencies

* **nested:** require limes v0.119.0 in redisreplay, pgstore and otelmetric ([0e69094](https://github.com/oleg-tkachuk/limes/commit/0e69094f0dbc708719b7cc3805fe5b759ad2af1d))

## [0.6.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.6.2...otelmetric%2Fv0.6.3) (2026-10-24)

### Dependencies

* **nested:** require limes v0.118.0 in redisreplay, pgstore and otelmetric ([b17ed0b](https://github.com/oleg-tkachuk/limes/commit/b17ed0b2d33abdf0d527d563de09dfb1725b3e64))

## [0.6.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.6.1...otelmetric%2Fv0.6.2) (2026-10-24)

### Dependencies

* **nested:** require limes v0.117.0 in redisreplay, pgstore and otelmetric ([2e8e6ac](https://github.com/oleg-tkachuk/limes/commit/2e8e6ac21e0ebe16cffd1bba3479e4712c17c96d))

## [0.6.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.6.0...otelmetric%2Fv0.6.1) (2026-10-24)

### Bug Fixes

* **otelmetric:** give the cache's flag gauges the dimensionless unit ([61fa892](https://github.com/oleg-tkachuk/limes/commit/61fa892da24d9988410e66faf5aef953555eced7))

## [0.6.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.5.0...otelmetric%2Fv0.6.0) (2026-10-22)

### Features

* **otelmetric:** report the revocation signal and the causes of a clear ([7973668](https://github.com/oleg-tkachuk/limes/commit/79736688237f3540d8b31e96abfe6e80474906d3))

### Dependencies

* **nested:** require limes v0.116.0 in redisreplay, pgstore and otelmetric ([6337464](https://github.com/oleg-tkachuk/limes/commit/633746442631b3d7ab0b6829a9859e90be57fe26))

## [0.5.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.4.4...otelmetric%2Fv0.5.0) (2026-10-22)

### Features

* **otelmetric:** report the revocation cache's narrow clears ([fb72fa0](https://github.com/oleg-tkachuk/limes/commit/fb72fa0313319ddd6799b55fe069ec9d0e264719))

### Dependencies

* **limes:** require limes v0.115.0 ([f4426e3](https://github.com/oleg-tkachuk/limes/commit/f4426e3d6784504618f568b7bb2864976fb8790e))

## [0.4.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.4.3...otelmetric%2Fv0.4.4) (2026-10-22)

### Dependencies

* **limes:** require limes v0.114.0 ([d90005b](https://github.com/oleg-tkachuk/limes/commit/d90005be6ce176a24a2d8f5c77d406e8d9876825))

## [0.4.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.4.2...otelmetric%2Fv0.4.3) (2026-10-22)

### Dependencies

* **limes:** require limes v0.113.0 ([9a1245b](https://github.com/oleg-tkachuk/limes/commit/9a1245b61460aca21afb367ba8a089b1e44ca339))

## [0.4.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.4.1...otelmetric%2Fv0.4.2) (2026-10-21)

### Dependencies

* **otelmetric:** require limes v0.112.0 ([ef4649e](https://github.com/oleg-tkachuk/limes/commit/ef4649e603df9e37b5d2259f768868db55600354))

## [0.4.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.4.0...otelmetric%2Fv0.4.1) (2026-10-21)

### Dependencies

* **otelmetric:** require limes v0.111.0 ([8653c18](https://github.com/oleg-tkachuk/limes/commit/8653c18399ccd3f190c87260c70bcce0c1f775df))

## [0.4.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.15...otelmetric%2Fv0.4.0) (2026-10-20)

### Features

* **otelmetric:** report a RevocationCache's counts as observable instruments ([aa1aca3](https://github.com/oleg-tkachuk/limes/commit/aa1aca36659e33b04832053515d65921212366a9))

## [0.3.15](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.14...otelmetric%2Fv0.3.15) (2026-10-20)

### Dependencies

* **otelmetric:** require limes v0.110.0 ([1ca1495](https://github.com/oleg-tkachuk/limes/commit/1ca1495b8dbd9407ddfefebbbdce4c398f2099e0))

## [0.3.14](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.13...otelmetric%2Fv0.3.14) (2026-10-20)

### Dependencies

* **otelmetric:** require limes v0.109.2 ([7b61016](https://github.com/oleg-tkachuk/limes/commit/7b61016235a5e32b7e5cc761c87bad1f726fa2a9))

## [0.3.13](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.12...otelmetric%2Fv0.3.13) (2026-10-20)

### Dependencies

* **otelmetric:** require limes v0.109.1 ([9d7f127](https://github.com/oleg-tkachuk/limes/commit/9d7f1271a6b52f977cea6ced86d410ce639db3b1))

## [0.3.12](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.11...otelmetric%2Fv0.3.12) (2026-10-20)

### Dependencies

* **otelmetric:** require limes v0.109.0 ([02d2651](https://github.com/oleg-tkachuk/limes/commit/02d26516280068506cf33562d4f380b48184a4b3))

## [0.3.11](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.10...otelmetric%2Fv0.3.11) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.108.3 ([d39c795](https://github.com/oleg-tkachuk/limes/commit/d39c79587b90011c80bb7fed778da1fc2e562895))

## [0.3.10](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.9...otelmetric%2Fv0.3.10) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.108.2 ([15df86f](https://github.com/oleg-tkachuk/limes/commit/15df86ffe0807e45d6526cd5eba5d51be43da7e7))

## [0.3.9](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.8...otelmetric%2Fv0.3.9) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.108.1 ([ff58dc9](https://github.com/oleg-tkachuk/limes/commit/ff58dc925a966aa60fbabc2e6d296679af18714a))

## [0.3.8](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.7...otelmetric%2Fv0.3.8) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.108.0 ([b6f45c9](https://github.com/oleg-tkachuk/limes/commit/b6f45c93c5f4945f2019b5b918952b6142686a46))

## [0.3.7](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.6...otelmetric%2Fv0.3.7) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.107.0 ([226b65b](https://github.com/oleg-tkachuk/limes/commit/226b65b6f36bddaa3c436789499e15f107425c05))

## [0.3.6](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.5...otelmetric%2Fv0.3.6) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.106.1 ([2f12a54](https://github.com/oleg-tkachuk/limes/commit/2f12a54cf72bffb27a84ee475bc058fbff5d566a))

## [0.3.5](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.4...otelmetric%2Fv0.3.5) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.105.0 ([5eaa6b6](https://github.com/oleg-tkachuk/limes/commit/5eaa6b6c05efc83fd0fbdd8706526bd0c84b0e15))

## [0.3.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.3...otelmetric%2Fv0.3.4) (2026-10-19)

### Bug Fixes

* **otelmetric:** count a charge refused by a request limit as request_limit_exceeded ([89f53bb](https://github.com/oleg-tkachuk/limes/commit/89f53bbac9c2ed40ab6e524ed39f373a14422a46))

### Dependencies

* **otelmetric:** require limes v0.104.1 ([583a676](https://github.com/oleg-tkachuk/limes/commit/583a676c474da102dd5a58233233c7ff4aafff9a))

## [0.3.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.2...otelmetric%2Fv0.3.3) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.103.0 ([13b9218](https://github.com/oleg-tkachuk/limes/commit/13b9218c08ba2e1f37ee0afc0142b62274490a58))

## [0.3.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.1...otelmetric%2Fv0.3.2) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.102.0 ([3e5fa60](https://github.com/oleg-tkachuk/limes/commit/3e5fa60533d199216764b836dfb4865c30e48a74))

## [0.3.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.3.0...otelmetric%2Fv0.3.1) (2026-10-19)

### Dependencies

* **otelmetric:** require limes v0.101.1 ([6dd530e](https://github.com/oleg-tkachuk/limes/commit/6dd530efa63043f6d01aaeb63c5dc3d6fe7fce7d))

## [0.3.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.2.0...otelmetric%2Fv0.3.0) (2026-10-18)

### ⚠ BREAKING CHANGES

* **otelmetric:** Instrument loses its type parameter, as meter.UsageStore
  did in limes v0.101.0.

### Code Refactoring

* **otelmetric:** instrument the non-generic meter.UsageStore ([e3bb01a](https://github.com/oleg-tkachuk/limes/commit/e3bb01a4aa25a72249f58427b8c5b252f52661bc))

### Dependencies

* **otelmetric:** require limes v0.101.0 ([f77e21f](https://github.com/oleg-tkachuk/limes/commit/f77e21f3d4091708513080883659acc093e04c09))

## [0.2.0](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.13...otelmetric%2Fv0.2.0) (2026-10-18)

### ⚠ BREAKING CHANGES

* **otelmetric:** Instrument takes and returns meter.UsageStore, which moved
  from limes in limes v0.100.0.

### Code Refactoring

* **otelmetric:** instrument a meter.UsageStore ([0e3e3e3](https://github.com/oleg-tkachuk/limes/commit/0e3e3e33595450ada21ac5a30facea01138ee43f))

### Dependencies

* **otelmetric:** require limes v0.100.0 ([f50815b](https://github.com/oleg-tkachuk/limes/commit/f50815b2b657e40b7ac8d75ca1eddc3f99897414))

## [0.1.13](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.12...otelmetric%2Fv0.1.13) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.99.1 ([e683863](https://github.com/oleg-tkachuk/limes/commit/e6838636ced05f0c4c7e1747143701478aaa2fcd))

## [0.1.12](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.11...otelmetric%2Fv0.1.12) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.99.0 ([2e4e03d](https://github.com/oleg-tkachuk/limes/commit/2e4e03d146679b33355a3c0b4ad4a58a7ae5076f))

## [0.1.11](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.10...otelmetric%2Fv0.1.11) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.98.0 ([7942b96](https://github.com/oleg-tkachuk/limes/commit/7942b96dc6ad2d747bb7be71a40791c03859a909))

## [0.1.10](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.9...otelmetric%2Fv0.1.10) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.96.0 ([d4408d2](https://github.com/oleg-tkachuk/limes/commit/d4408d23d18b373487054b96ae05ac3fbdb9a718))

## [0.1.9](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.8...otelmetric%2Fv0.1.9) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.95.8 ([a1551f9](https://github.com/oleg-tkachuk/limes/commit/a1551f9f925714eeebf85cf5280174392897f72d))

## [0.1.8](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.7...otelmetric%2Fv0.1.8) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.95.4 ([89f10c2](https://github.com/oleg-tkachuk/limes/commit/89f10c253c060289c7125770703905900409454c))
* **otelmetric:** require limes v0.95.5 ([d7b53d2](https://github.com/oleg-tkachuk/limes/commit/d7b53d207bbd43fe84ac92deac098782332c9d56))

## [0.1.7](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.6...otelmetric%2Fv0.1.7) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.95.0 ([c590548](https://github.com/oleg-tkachuk/limes/commit/c5905484802dd4c86f97d5300afad8e50660d4c7))

## [0.1.6](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.5...otelmetric%2Fv0.1.6) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.92.0 ([7f3687a](https://github.com/oleg-tkachuk/limes/commit/7f3687a65c63754147893314ff1b6098bece9026))

## [0.1.5](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.4...otelmetric%2Fv0.1.5) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.91.0 ([d9ea91b](https://github.com/oleg-tkachuk/limes/commit/d9ea91b2929f5f942c7b00716ec74e38c565065c))

## [0.1.4](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.3...otelmetric%2Fv0.1.4) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.90.0 ([3d63aaa](https://github.com/oleg-tkachuk/limes/commit/3d63aaa419d9753bff3e6d848bc4cfebc7c7e163))

## [0.1.3](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.2...otelmetric%2Fv0.1.3) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.87.0 ([79bab4a](https://github.com/oleg-tkachuk/limes/commit/79bab4a3c06de1f585620b56cad8955becda83e0))

## [0.1.2](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.1...otelmetric%2Fv0.1.2) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.86.0 ([341b52c](https://github.com/oleg-tkachuk/limes/commit/341b52c83abcf3390f5aa9f4482927a48a0fa623))

## [0.1.1](https://github.com/oleg-tkachuk/limes/compare/otelmetric%2Fv0.1.0...otelmetric%2Fv0.1.1) (2026-10-18)

### Dependencies

* **otelmetric:** require limes v0.85.0 ([ee24531](https://github.com/oleg-tkachuk/limes/commit/ee24531d8535137212c1fb9cc8cdb8a927983f7a))

## [0.1.0](https://github.com/oleg-tkachuk/limes/releases/tag/otelmetric/v0.1.0)
