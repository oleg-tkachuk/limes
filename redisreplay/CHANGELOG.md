# Changelog

Every release of the redisreplay module, newest first, from its release notes. Written by the release pull request before each release is tagged (.github/ci/release-plan.ts); not edited by hand.

## [0.5.1](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.5.0...redisreplay%2Fv0.5.1) (2026-12-29)

### Bug Fixes

* **redisreplay:** refuse new proofs past Redis's maxmemory ([8702ec1](https://github.com/oleg-tkachuk/limes/commit/8702ec1672cbcccab50da959df974510b886a3c2))

## [0.5.0](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.4.5...redisreplay%2Fv0.5.0) (2026-12-29)

### ⚠ BREAKING CHANGES

* **redisreplay:** Seen over a Redis out of reach, loading or timing out
  returns limes.ErrStoreUnavailable, store_unavailable, 503, wrapping the
  client's error; it returned that error alone, internal, 500.

### Bug Fixes

* **redisreplay:** tell the client's own retry from a replay ([01b09e6](https://github.com/oleg-tkachuk/limes/commit/01b09e6c80e86166072aeeefb004a439f74aff2e))

### Dependencies

* require limes v0.189.0

## [0.4.5](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.4.4...redisreplay%2Fv0.4.5) (2026-12-14)

### Dependencies

* require limes v0.188.0

## [0.4.4](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.4.3...redisreplay%2Fv0.4.4) (2026-11-16)

### Dependencies

* require limes v0.187.1

## [0.4.3](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.4.2...redisreplay%2Fv0.4.3) (2026-11-12)

### Dependencies

* require limes v0.178.0

## [0.4.2](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.4.1...redisreplay%2Fv0.4.2) (2026-11-12)

### Dependencies

* require limes v0.177.1

## [0.4.1](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.4.0...redisreplay%2Fv0.4.1) (2026-11-10)

### Dependencies

* require limes v0.175.0

## [0.4.0](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.23...redisreplay%2Fv0.4.0) (2026-11-06)

### ⚠ BREAKING CHANGES

* **redisreplay:** refuse a holder past its share with dpop.ErrReplayQuota

### Features

* **redisreplay:** refuse a holder past its share with dpop.ErrReplayQuota ([a545463](https://github.com/oleg-tkachuk/limes/commit/a545463b138023a1a669d74358a5ade744214ed2))

### Dependencies

* require limes v0.168.0

## [0.3.23](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.22...redisreplay%2Fv0.3.23) (2026-11-03)

### Dependencies

* require limes v0.156.0

## [0.3.22](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.21...redisreplay%2Fv0.3.22) (2026-11-03)

### Dependencies

* require limes v0.155.0

## [0.3.21](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.20...redisreplay%2Fv0.3.21) (2026-11-03)

### Dependencies

* require limes v0.154.0

## [0.3.20](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.19...redisreplay%2Fv0.3.20) (2026-11-02)

### Dependencies

* require limes v0.153.0

## [0.3.19](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.18...redisreplay%2Fv0.3.19) (2026-11-02)

### Dependencies

* require limes v0.152.0

## [0.3.18](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.17...redisreplay%2Fv0.3.18) (2026-11-02)

### Dependencies

* require limes v0.151.0

## [0.3.17](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.16...redisreplay%2Fv0.3.17) (2026-11-02)

### Dependencies

* require limes v0.150.0

## [0.3.16](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.15...redisreplay%2Fv0.3.16) (2026-11-02)

### Dependencies

* require limes v0.149.0

## [0.3.15](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.14...redisreplay%2Fv0.3.15) (2026-11-02)

### Dependencies

* require limes v0.148.4

## [0.3.14](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.13...redisreplay%2Fv0.3.14) (2026-11-01)

### Dependencies

* require limes v0.148.3

## [0.3.13](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.12...redisreplay%2Fv0.3.13) (2026-11-01)

### Dependencies

* require limes v0.148.2

## [0.3.12](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.11...redisreplay%2Fv0.3.12) (2026-11-01)

### Dependencies

* require limes v0.148.1

## [0.3.11](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.10...redisreplay%2Fv0.3.11) (2026-11-01)

### Dependencies

* require limes v0.148.0

## [0.3.10](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.9...redisreplay%2Fv0.3.10) (2026-11-01)

### Dependencies

* require limes v0.147.0

## [0.3.9](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.8...redisreplay%2Fv0.3.9) (2026-11-01)

### Dependencies

* require limes v0.146.0

## [0.3.8](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.7...redisreplay%2Fv0.3.8) (2026-11-01)

### Bug Fixes

* **ci:** keep one blank line between changelog entries ([2731a80](https://github.com/oleg-tkachuk/limes/commit/2731a809301ea41dfa670e5db138a93b01488c13))

### Dependencies

* require limes v0.145.0

## [0.3.7](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.6...redisreplay%2Fv0.3.7) (2026-10-31)

### Dependencies

* require limes v0.144.0

## [0.3.6](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.5...redisreplay%2Fv0.3.6) (2026-10-31)

### Dependencies

* **nested:** require limes v0.143.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([d5ea9e8](https://github.com/oleg-tkachuk/limes/commit/d5ea9e8020b4e8fabdcd05828fca8d62e416d349))

## [0.3.5](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.4...redisreplay%2Fv0.3.5) (2026-10-31)

### Dependencies

* **nested:** require limes v0.142.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([0f40a43](https://github.com/oleg-tkachuk/limes/commit/0f40a43e956e53350e48a54252f842f8f4251f44))

## [0.3.4](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.3...redisreplay%2Fv0.3.4) (2026-10-30)

### Dependencies

* **nested:** require limes v0.141.1 in redisreplay, pgstore, otelmetric, exchange and biscuit ([9c8bb9c](https://github.com/oleg-tkachuk/limes/commit/9c8bb9c8362dca5ae232b11bb8780d42934f0a5f))

## [0.3.3](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.2...redisreplay%2Fv0.3.3) (2026-10-30)

### Dependencies

* **nested:** require limes v0.141.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([12e7580](https://github.com/oleg-tkachuk/limes/commit/12e75800dd62f8ea793bd9a7c6b3ea3c790367d9))

## [0.3.2](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.1...redisreplay%2Fv0.3.2) (2026-10-30)

### Dependencies

* **nested:** require limes v0.140.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([970e6a6](https://github.com/oleg-tkachuk/limes/commit/970e6a602e8e608b0ea377ce6da8be4ea4b2c223))

## [0.3.1](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.3.0...redisreplay%2Fv0.3.1) (2026-10-29)

### Dependencies

* **nested:** require limes v0.139.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([54109c4](https://github.com/oleg-tkachuk/limes/commit/54109c4018282ced403f4f4a0706ab07d648e4e1))

## [0.3.0](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.17...redisreplay%2Fv0.3.0) (2026-10-29)

### Features

* **redisreplay:** give every error a code ([fb83b74](https://github.com/oleg-tkachuk/limes/commit/fb83b749b2af233fd34efcd0563578571a1a2574))

## [0.2.17](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.16...redisreplay%2Fv0.2.17) (2026-10-29)

### Dependencies

* **nested:** require limes v0.138.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([ee2c884](https://github.com/oleg-tkachuk/limes/commit/ee2c8849e451c1141db9eab4ef2aebad879ed021))

## [0.2.16](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.15...redisreplay%2Fv0.2.16) (2026-10-29)

### Dependencies

* **nested:** require limes v0.137.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([fda9bc1](https://github.com/oleg-tkachuk/limes/commit/fda9bc1252d26c8f6693373b2cde5c279b5f8bcf))

## [0.2.15](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.14...redisreplay%2Fv0.2.15) (2026-10-29)

### Dependencies

* **nested:** require limes v0.136.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([62f5fa7](https://github.com/oleg-tkachuk/limes/commit/62f5fa782dea695e1091522eea0f6be92993105c))

## [0.2.14](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.13...redisreplay%2Fv0.2.14) (2026-10-29)

### Dependencies

* **nested:** require limes v0.135.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([9afd08b](https://github.com/oleg-tkachuk/limes/commit/9afd08b7ea891b967105f91e1694802c213cd8a6))

## [0.2.13](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.12...redisreplay%2Fv0.2.13) (2026-10-29)

### Dependencies

* **nested:** require limes v0.134.0 in redisreplay, pgstore, otelmetric, exchange and biscuit ([f043a34](https://github.com/oleg-tkachuk/limes/commit/f043a348f3ef97df23b295aeb0e05703fcbf639b))

## [0.2.12](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.11...redisreplay%2Fv0.2.12) (2026-10-29)

### Dependencies

* **nested:** require limes v0.133.1 in redisreplay, pgstore, otelmetric, exchange and biscuit ([1f03a8e](https://github.com/oleg-tkachuk/limes/commit/1f03a8e7dfdd589f553b87bb53d0e1b2566c7701))

## [0.2.11](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.10...redisreplay%2Fv0.2.11) (2026-10-29)

### Dependencies

* **nested:** require limes v0.133.0 in redisreplay, pgstore, otelmetric and exchange ([d5373bc](https://github.com/oleg-tkachuk/limes/commit/d5373bc126382d781533d0c9f83fbb2793a9b365))

## [0.2.10](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.9...redisreplay%2Fv0.2.10) (2026-10-28)

### Dependencies

* **nested:** require limes v0.132.1 in redisreplay, pgstore, otelmetric and exchange ([629ddf8](https://github.com/oleg-tkachuk/limes/commit/629ddf8dad552d2cb97c2d7130d1b35b43866354))

## [0.2.9](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.8...redisreplay%2Fv0.2.9) (2026-10-28)

### Dependencies

* **nested:** require limes v0.132.0 in redisreplay, pgstore, otelmetric and exchange ([d104778](https://github.com/oleg-tkachuk/limes/commit/d1047787a3f4f763e193a4ad77bad24fc69ab375))

## [0.2.8](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.7...redisreplay%2Fv0.2.8) (2026-10-28)

### Dependencies

* **nested:** require limes v0.131.2 in redisreplay, pgstore, otelmetric and exchange ([216e112](https://github.com/oleg-tkachuk/limes/commit/216e112da792b285bc127de73bc050494c805240))

## [0.2.7](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.6...redisreplay%2Fv0.2.7) (2026-10-28)

### Dependencies

* **nested:** require limes v0.131.1 in redisreplay, pgstore, otelmetric and exchange ([13fde12](https://github.com/oleg-tkachuk/limes/commit/13fde12c521612b0347f6f9e493031824b9370b1))

## [0.2.6](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.5...redisreplay%2Fv0.2.6) (2026-10-27)

### Dependencies

* **nested:** require limes v0.131.0 in redisreplay, pgstore, otelmetric and exchange ([66075e5](https://github.com/oleg-tkachuk/limes/commit/66075e53b124aaf011f2a9e89a30dadfe95b9f79))

## [0.2.5](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.4...redisreplay%2Fv0.2.5) (2026-10-27)

### Dependencies

* **nested:** require limes v0.130.0 in redisreplay, pgstore, otelmetric and exchange ([e5bb6f3](https://github.com/oleg-tkachuk/limes/commit/e5bb6f30613958e3e31da96687713404b19f8164))

## [0.2.4](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.3...redisreplay%2Fv0.2.4) (2026-10-27)

### Dependencies

* **nested:** require limes v0.129.0 in redisreplay, pgstore, otelmetric and exchange ([21409b6](https://github.com/oleg-tkachuk/limes/commit/21409b62c3629c3a77063cf71cdc27928dc40541))

## [0.2.3](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.2...redisreplay%2Fv0.2.3) (2026-10-27)

### Dependencies

* **nested:** require limes v0.128.0 in redisreplay, pgstore, otelmetric and exchange ([aed9664](https://github.com/oleg-tkachuk/limes/commit/aed966419b3fc73000d172ad5cb9002412e52991))

## [0.2.2](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.1...redisreplay%2Fv0.2.2) (2026-10-27)

### Dependencies

* **nested:** require limes v0.127.0 in redisreplay, pgstore, otelmetric and exchange ([3d8c272](https://github.com/oleg-tkachuk/limes/commit/3d8c2725dcdf02d0a22b63f595bc378946108feb))

## [0.2.1](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.2.0...redisreplay%2Fv0.2.1) (2026-10-27)

### Dependencies

* **nested:** require limes v0.126.0 in redisreplay, pgstore and otelmetric ([76e4da9](https://github.com/oleg-tkachuk/limes/commit/76e4da98fd7bab9481656c875f4f37d1a3c62ba9))

## [0.2.0](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.74...redisreplay%2Fv0.2.0) (2026-10-27)

### ⚠ BREAKING CHANGES

* every uuid.UUID in the API is the standard library's,
  where it was github.com/google/uuid's, and the go directive is 1.27.0.

### Code Refactoring

* use the standard library's uuid ([df229dc](https://github.com/oleg-tkachuk/limes/commit/df229dcc24b7c5f2a8a949c11619040f165d84f2))

## [0.1.74](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.73...redisreplay%2Fv0.1.74) (2026-10-25)

### Dependencies

* **nested:** require limes v0.125.1 in redisreplay, pgstore and otelmetric ([1787c9e](https://github.com/oleg-tkachuk/limes/commit/1787c9ebac5a24a4f7eb9950bacc12ca7ba90321))

## [0.1.73](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.72...redisreplay%2Fv0.1.73) (2026-10-25)

### Dependencies

* **nested:** require limes v0.125.0 in redisreplay, pgstore and otelmetric ([419627b](https://github.com/oleg-tkachuk/limes/commit/419627b723b8fbeaf7b74d9986ca493ed41b5ada))

## [0.1.72](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.71...redisreplay%2Fv0.1.72) (2026-10-25)

### Dependencies

* **nested:** require limes v0.124.0 in redisreplay, pgstore and otelmetric ([65a08f7](https://github.com/oleg-tkachuk/limes/commit/65a08f75110e9b564f4f3d1144fe8438f4f5a8c8))

## [0.1.71](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.70...redisreplay%2Fv0.1.71) (2026-10-24)

### Dependencies

* **nested:** require limes v0.123.0 in redisreplay, pgstore and otelmetric ([1fd8ec0](https://github.com/oleg-tkachuk/limes/commit/1fd8ec03f49bf5ca86871046b5101cd27784fc0d))

## [0.1.70](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.69...redisreplay%2Fv0.1.70) (2026-10-24)

### Dependencies

* **nested:** require limes v0.122.0 in redisreplay, pgstore and otelmetric ([aca6cf2](https://github.com/oleg-tkachuk/limes/commit/aca6cf2da604388650c7b8fac15166af5d3158f6))

## [0.1.69](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.68...redisreplay%2Fv0.1.69) (2026-10-24)

### Dependencies

* **nested:** require limes v0.121.0 in redisreplay, pgstore and otelmetric ([a6d6a5f](https://github.com/oleg-tkachuk/limes/commit/a6d6a5f608ab522e405499a766b3e328aab1b1e2))

## [0.1.68](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.67...redisreplay%2Fv0.1.68) (2026-10-24)

### Dependencies

* **nested:** require limes v0.120.0 in redisreplay, pgstore and otelmetric ([afe2c54](https://github.com/oleg-tkachuk/limes/commit/afe2c541c0ea3613de7147177365ccfa1591d7e6))

## [0.1.67](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.66...redisreplay%2Fv0.1.67) (2026-10-24)

### Dependencies

* **nested:** require limes v0.119.0 in redisreplay, pgstore and otelmetric ([0e69094](https://github.com/oleg-tkachuk/limes/commit/0e69094f0dbc708719b7cc3805fe5b759ad2af1d))

## [0.1.66](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.65...redisreplay%2Fv0.1.66) (2026-10-24)

### Dependencies

* **nested:** require limes v0.118.0 in redisreplay, pgstore and otelmetric ([b17ed0b](https://github.com/oleg-tkachuk/limes/commit/b17ed0b2d33abdf0d527d563de09dfb1725b3e64))

## [0.1.65](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.64...redisreplay%2Fv0.1.65) (2026-10-24)

### Dependencies

* **nested:** require limes v0.117.0 in redisreplay, pgstore and otelmetric ([2e8e6ac](https://github.com/oleg-tkachuk/limes/commit/2e8e6ac21e0ebe16cffd1bba3479e4712c17c96d))

## [0.1.64](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.63...redisreplay%2Fv0.1.64) (2026-10-22)

### Dependencies

* **nested:** require limes v0.116.0 in redisreplay, pgstore and otelmetric ([6337464](https://github.com/oleg-tkachuk/limes/commit/633746442631b3d7ab0b6829a9859e90be57fe26))

## [0.1.63](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.62...redisreplay%2Fv0.1.63) (2026-10-22)

### Dependencies

* **limes:** require limes v0.115.0 ([f4426e3](https://github.com/oleg-tkachuk/limes/commit/f4426e3d6784504618f568b7bb2864976fb8790e))

## [0.1.62](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.61...redisreplay%2Fv0.1.62) (2026-10-22)

### Dependencies

* **limes:** require limes v0.114.0 ([d90005b](https://github.com/oleg-tkachuk/limes/commit/d90005be6ce176a24a2d8f5c77d406e8d9876825))

## [0.1.61](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.60...redisreplay%2Fv0.1.61) (2026-10-22)

### Dependencies

* **limes:** require limes v0.113.0 ([9a1245b](https://github.com/oleg-tkachuk/limes/commit/9a1245b61460aca21afb367ba8a089b1e44ca339))

## [0.1.60](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.59...redisreplay%2Fv0.1.60) (2026-10-21)

### Dependencies

* **redisreplay:** require limes v0.112.0 ([9578983](https://github.com/oleg-tkachuk/limes/commit/9578983d95e388144b51ff576e0100362405d861))

## [0.1.59](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.58...redisreplay%2Fv0.1.59) (2026-10-21)

### Dependencies

* **redisreplay:** require limes v0.111.0 ([dcd0dd7](https://github.com/oleg-tkachuk/limes/commit/dcd0dd7bb3aaec526f4a672ef6317fd90b16bca4))

## [0.1.58](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.57...redisreplay%2Fv0.1.58) (2026-10-20)

### Dependencies

* **redisreplay:** require limes v0.110.0 ([2f1e056](https://github.com/oleg-tkachuk/limes/commit/2f1e056a6a6c2926419bfc7f49aaeaeeaa0f8d9a))

## [0.1.57](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.56...redisreplay%2Fv0.1.57) (2026-10-20)

### Dependencies

* **redisreplay:** require limes v0.109.2 ([38b93c8](https://github.com/oleg-tkachuk/limes/commit/38b93c8917a6b19432479a2994ee4e4d5538ee68))

## [0.1.56](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.55...redisreplay%2Fv0.1.56) (2026-10-20)

### Dependencies

* **redisreplay:** require limes v0.109.1 ([d0f5574](https://github.com/oleg-tkachuk/limes/commit/d0f55743226cfa20a2be9f46751e95075b383b53))

## [0.1.55](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.54...redisreplay%2Fv0.1.55) (2026-10-20)

### Dependencies

* **redisreplay:** require limes v0.109.0 ([11deac2](https://github.com/oleg-tkachuk/limes/commit/11deac2a08ea539fa583accf319bb782faba52a7))

## [0.1.54](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.53...redisreplay%2Fv0.1.54) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.108.3 ([dcff0f4](https://github.com/oleg-tkachuk/limes/commit/dcff0f42f430ac958f7ee97bdc15c79ac959f618))

## [0.1.53](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.52...redisreplay%2Fv0.1.53) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.108.2 ([e60cb20](https://github.com/oleg-tkachuk/limes/commit/e60cb208654c9d35468c137d397c8d03cfc24407))

## [0.1.52](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.51...redisreplay%2Fv0.1.52) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.108.1 ([a9c61e1](https://github.com/oleg-tkachuk/limes/commit/a9c61e1b39e42fd635879909666874d453754b54))

## [0.1.51](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.50...redisreplay%2Fv0.1.51) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.108.0 ([88c843b](https://github.com/oleg-tkachuk/limes/commit/88c843b9909e4e7b5ca013326cddcf07c65878a7))

## [0.1.50](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.49...redisreplay%2Fv0.1.50) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.107.0 ([524e04d](https://github.com/oleg-tkachuk/limes/commit/524e04d8dc1e4e89a6b4a0b6e1905aae256a671f))

## [0.1.49](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.48...redisreplay%2Fv0.1.49) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.106.1 ([ce20f27](https://github.com/oleg-tkachuk/limes/commit/ce20f27e1f458c96bf1b718c7f5f6f55d1b86f7d))

## [0.1.48](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.47...redisreplay%2Fv0.1.48) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.106.0 ([a5ae214](https://github.com/oleg-tkachuk/limes/commit/a5ae2148dec0678d87e28d05d81a39617ca57ec8))

## [0.1.47](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.46...redisreplay%2Fv0.1.47) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.105.0 ([4889759](https://github.com/oleg-tkachuk/limes/commit/4889759dc784f49b7161b557db51d99a3b28bbde))

## [0.1.46](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.45...redisreplay%2Fv0.1.46) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.104.1 ([d64c9b7](https://github.com/oleg-tkachuk/limes/commit/d64c9b740fe6fae1048d3c7f84913721408309f4))

## [0.1.45](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.44...redisreplay%2Fv0.1.45) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.104.0 ([7082c16](https://github.com/oleg-tkachuk/limes/commit/7082c16d7ca8b1c3e72f12da71a16c0797aa874a))

## [0.1.44](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.43...redisreplay%2Fv0.1.44) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.103.0 ([f051b99](https://github.com/oleg-tkachuk/limes/commit/f051b99cc97c9910c96b591c30544c7e7ab3678f))

## [0.1.43](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.42...redisreplay%2Fv0.1.43) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.102.0 ([282d2d6](https://github.com/oleg-tkachuk/limes/commit/282d2d6f6ce02bd0d149a62dafc99662281b762e))

## [0.1.42](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.41...redisreplay%2Fv0.1.42) (2026-10-19)

### Dependencies

* **redisreplay:** require limes v0.101.1 ([0ea51b6](https://github.com/oleg-tkachuk/limes/commit/0ea51b66691bc47faa47b79f3ff2ba7dcfb5df6b))

## [0.1.41](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.40...redisreplay%2Fv0.1.41) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.101.0 ([f93e11a](https://github.com/oleg-tkachuk/limes/commit/f93e11af0a767dd3e72e5fb03c9b35344a8f6957))

## [0.1.40](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.39...redisreplay%2Fv0.1.40) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.100.0 ([d9d5008](https://github.com/oleg-tkachuk/limes/commit/d9d50087eeae8546b6491ba7d48cb64a644988c0))

## [0.1.39](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.38...redisreplay%2Fv0.1.39) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.99.1 ([6e9e47c](https://github.com/oleg-tkachuk/limes/commit/6e9e47c91fc4845dfc75d9b4ab385429c017748d))

## [0.1.38](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.37...redisreplay%2Fv0.1.38) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.99.0 ([3ae023d](https://github.com/oleg-tkachuk/limes/commit/3ae023d8f6e0829bbac4e6a972d4d3f5e80a8269))

## [0.1.37](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.36...redisreplay%2Fv0.1.37) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.98.0 ([fb480ab](https://github.com/oleg-tkachuk/limes/commit/fb480ab6574731fabdfc13711dd66bf611fa9731))

## [0.1.36](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.35...redisreplay%2Fv0.1.36) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.96.0 ([bc65d54](https://github.com/oleg-tkachuk/limes/commit/bc65d54db87962ac25d7e3c737b1f907a46217bb))

## [0.1.35](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.34...redisreplay%2Fv0.1.35) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.95.8 ([ac3a163](https://github.com/oleg-tkachuk/limes/commit/ac3a163a9a76f2710e16302fc3543ee20d44f35c))

## [0.1.34](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.33...redisreplay%2Fv0.1.34) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.95.5 ([e772a85](https://github.com/oleg-tkachuk/limes/commit/e772a85e9f0b1b2d16dfa709a554574baa6e384c))

## [0.1.33](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.32...redisreplay%2Fv0.1.33) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.95.3 ([b222f0c](https://github.com/oleg-tkachuk/limes/commit/b222f0c830faf3d7431e163b2132bf1fce9e98ce))

## [0.1.32](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.31...redisreplay%2Fv0.1.32) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.95.0 ([0e94e72](https://github.com/oleg-tkachuk/limes/commit/0e94e7236012e5c03d4fd82c550ef509ebb95a87))

## [0.1.31](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.30...redisreplay%2Fv0.1.31) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.94.1 ([9038777](https://github.com/oleg-tkachuk/limes/commit/9038777e9933b2b1a16b8af94bc5e8912f9a3ffc))

## [0.1.30](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.29...redisreplay%2Fv0.1.30) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.93.4 ([24fab60](https://github.com/oleg-tkachuk/limes/commit/24fab60d240132f746214c8aa7dced5a44d454f5))

## [0.1.29](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.28...redisreplay%2Fv0.1.29) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.92.0 ([62e0de1](https://github.com/oleg-tkachuk/limes/commit/62e0de19d9ba46664a42dc8bc9b7b2160a8d4396))

## [0.1.28](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.27...redisreplay%2Fv0.1.28) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.91.0 ([886fb74](https://github.com/oleg-tkachuk/limes/commit/886fb74d19751a95052654e94cf48765613bb704))

## [0.1.27](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.26...redisreplay%2Fv0.1.27) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.90.0 ([0e2b207](https://github.com/oleg-tkachuk/limes/commit/0e2b207f7e459067fb58840a49358d30809eb562))

## [0.1.26](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.25...redisreplay%2Fv0.1.26) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.88.0 ([5d99fed](https://github.com/oleg-tkachuk/limes/commit/5d99fedb05bf195d112902e87b3681bd0bad08bd))

## [0.1.25](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.24...redisreplay%2Fv0.1.25) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.86.0 ([e0a40b2](https://github.com/oleg-tkachuk/limes/commit/e0a40b288bb1811a36896d523485a5435d981a67))

## [0.1.24](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.23...redisreplay%2Fv0.1.24) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.85.0 ([2bfb262](https://github.com/oleg-tkachuk/limes/commit/2bfb262eca88d544d8b615427362e939273c5eea))

## [0.1.23](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.22...redisreplay%2Fv0.1.23) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.84.0 ([9d3afdd](https://github.com/oleg-tkachuk/limes/commit/9d3afddeb4a75452d3f0f39f0c145fb9a0495f0a))

## [0.1.22](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.21...redisreplay%2Fv0.1.22) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.82.0 ([f7faa79](https://github.com/oleg-tkachuk/limes/commit/f7faa797c2b5d2bdf9836842b079ec2090167740))

## [0.1.21](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.20...redisreplay%2Fv0.1.21) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.81.0 ([269d7cc](https://github.com/oleg-tkachuk/limes/commit/269d7cc612a0419846d00517ca584d65d1df576f))

## [0.1.20](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.19...redisreplay%2Fv0.1.20) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.80.0 ([8f83b63](https://github.com/oleg-tkachuk/limes/commit/8f83b63848dfbab2c557980877b9efcab9ea785c))

## [0.1.19](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.18...redisreplay%2Fv0.1.19) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.79.0 ([7f14885](https://github.com/oleg-tkachuk/limes/commit/7f14885f38fa3087600d9d716ad745da59676511))

## [0.1.18](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.17...redisreplay%2Fv0.1.18) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.78.2 ([a852870](https://github.com/oleg-tkachuk/limes/commit/a852870bc99652ea6b50b123f86740812c7d1eef))

## [0.1.17](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.16...redisreplay%2Fv0.1.17) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.78.0 ([8670856](https://github.com/oleg-tkachuk/limes/commit/86708561a8589811adde13c569ac7f512f1d881e))

## [0.1.16](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.15...redisreplay%2Fv0.1.16) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.77.4 ([e484054](https://github.com/oleg-tkachuk/limes/commit/e484054f86b5d837f2e6008c8e9713e4692383fc))

## [0.1.15](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.14...redisreplay%2Fv0.1.15) (2026-10-18)

### Dependencies

* **redisreplay:** require limes v0.77.2 ([6987e05](https://github.com/oleg-tkachuk/limes/commit/6987e05353270eec539bbd8de5bd77aedcad49d0))

## [0.1.14](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.13...redisreplay%2Fv0.1.14) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.77.0 ([27bcaf3](https://github.com/oleg-tkachuk/limes/commit/27bcaf3d5f39cb3daa9b5707d3cda6991947e8f3))

## [0.1.13](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.12...redisreplay%2Fv0.1.13) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.76.0 ([490573b](https://github.com/oleg-tkachuk/limes/commit/490573b85dcc6303f4b344c13315d335f1eb9db0))

## [0.1.12](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.11...redisreplay%2Fv0.1.12) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.74.0 ([7b2e31b](https://github.com/oleg-tkachuk/limes/commit/7b2e31b46bd0fa8ec82cd188ba27a42c0789d67c))

## [0.1.11](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.10...redisreplay%2Fv0.1.11) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.73.0 ([5be6875](https://github.com/oleg-tkachuk/limes/commit/5be6875b601a0b3e3b8ab00a491117f01d10e6e3))

## [0.1.10](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.9...redisreplay%2Fv0.1.10) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.70.1 ([7544d69](https://github.com/oleg-tkachuk/limes/commit/7544d6907a4a6f44c23df7e1f6459cc4ce05145c))

## [0.1.9](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.8...redisreplay%2Fv0.1.9) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.69.0 ([86ccd74](https://github.com/oleg-tkachuk/limes/commit/86ccd740cc3beebf17643680d6e808292dd0f98e))

## [0.1.8](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.7...redisreplay%2Fv0.1.8) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.67.0 ([3d37afa](https://github.com/oleg-tkachuk/limes/commit/3d37afab6115a921b4f26cc8038630de4205332d))

## [0.1.7](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.6...redisreplay%2Fv0.1.7) (2026-10-17)

### Dependencies

* **redisreplay:** require limes v0.66.1 ([9fa786b](https://github.com/oleg-tkachuk/limes/commit/9fa786b42b04953e0783fae6e1fe709a1bce65d9))

## [0.1.6](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.5...redisreplay%2Fv0.1.6) (2026-10-15)

### Dependencies

* **redisreplay:** require limes v0.66.0 ([0ebe65a](https://github.com/oleg-tkachuk/limes/commit/0ebe65aa5cf4b79047ea15ea481f25d44c769154))

## [0.1.5](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.4...redisreplay%2Fv0.1.5) (2026-10-15)

### Dependencies

* **redisreplay:** require limes v0.65.0 ([fd4700c](https://github.com/oleg-tkachuk/limes/commit/fd4700c5a5f237ede0ff60704f018e311055d997))

## [0.1.4](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.3...redisreplay%2Fv0.1.4) (2026-10-15)

### Dependencies

* **redisreplay:** require limes v0.64.3 ([baf1be9](https://github.com/oleg-tkachuk/limes/commit/baf1be99e5f23793f76bc41aa5753ed2d00eb45f))

## [0.1.3](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.2...redisreplay%2Fv0.1.3) (2026-10-14)

## [0.1.2](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.1...redisreplay%2Fv0.1.2) (2026-10-14)

## [0.1.1](https://github.com/oleg-tkachuk/limes/compare/redisreplay%2Fv0.1.0...redisreplay%2Fv0.1.1) (2026-10-14)

## [0.1.0](https://github.com/oleg-tkachuk/limes/releases/tag/redisreplay/v0.1.0)
