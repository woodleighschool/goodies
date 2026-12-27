# Changelog

## [3.0.0](https://github.com/woodleighschool/goodies/compare/auth/v2.0.0...auth/v3.0.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **auth:** match SSO accounts by verified OIDC or Entra identity

### Features

* **auth:** match SSO accounts by verified OIDC or Entra identity ([7de1397](https://github.com/woodleighschool/goodies/commit/7de1397a16d75bc30b4a721fe9b47b40f3c684fb))

## [2.0.0](https://github.com/woodleighschool/goodies/compare/auth/v1.2.1...auth/v2.0.0) (2026-12-27)


### ⚠ BREAKING CHANGES

* **auth:** import auth/v2, supply LoadPermissions for resource access and mount the password limiter before session loading. Register protected routes and sessions with the new Huma groups.

### Features

* **auth:** authorize routes with permissions loaded once per request ([35b08ad](https://github.com/woodleighschool/goodies/commit/35b08ad75593a28d1c8702bcd7ef5b485449320f))

## [1.2.1](https://github.com/woodleighschool/goodies/compare/auth/v1.2.0...auth/v1.2.1) (2026-12-17)


### Bug Fixes

* **go:** update module github.com/coreos/go-oidc/v3 (v3.21.0 → v3.22.0) ([#220](https://github.com/woodleighschool/goodies/issues/220)) ([07c6de7](https://github.com/woodleighschool/goodies/commit/07c6de766986191344f0be771bdbf57d45a01de4))
* **go:** update module github.com/danielgtaylor/huma/v2 (v2.40.0 → v2.41.0) ([#182](https://github.com/woodleighschool/goodies/issues/182)) ([2b0ccf1](https://github.com/woodleighschool/goodies/commit/2b0ccf125c1ba9ce9c95a058fec8fa75213d5bec))

## [1.2.0](https://github.com/woodleighschool/goodies/compare/auth/v1.1.0...auth/v1.2.0) (2026-11-12)


### Features

* **auth:** expose verified OIDC identities ([eb85a57](https://github.com/woodleighschool/goodies/commit/eb85a57a3a9c1eafd2d91b866df97ff83d5e2726))


### Bug Fixes

* **go:** update module github.com/danielgtaylor/huma/v2 (v2.39.1 → v2.40.0) ([#129](https://github.com/woodleighschool/goodies/issues/129)) ([d3d77a9](https://github.com/woodleighschool/goodies/commit/d3d77a91cb54d37157b9169b70419113be0e6f31))
* **go:** update module golang.org/x/oauth2 (v0.37.0 → v0.38.0) ([#161](https://github.com/woodleighschool/goodies/issues/161)) ([9b0b2f0](https://github.com/woodleighschool/goodies/commit/9b0b2f0158fd56ddc179858566b7e64e4d5a5955))

## [1.1.0](https://github.com/woodleighschool/goodies/compare/auth/v1.0.0...auth/v1.1.0) (2026-09-12)


### Features

* **go:** update module golang.org/x/oauth2 (v0.36.0 → v0.37.0) ([#30](https://github.com/woodleighschool/goodies/issues/30)) ([658a3c3](https://github.com/woodleighschool/goodies/commit/658a3c30bded7ac6355e8a083f885d98aa04c232))
* **go:** update module golang.org/x/time (v0.15.0 → v0.16.0) ([#31](https://github.com/woodleighschool/goodies/issues/31)) ([1d0fe18](https://github.com/woodleighschool/goodies/commit/1d0fe183ae94c89757008b291af81f3f528269dd))


### Miscellaneous Chores

* move to mise monorepo ([7450e2e](https://github.com/woodleighschool/goodies/commit/7450e2e11907ea1f1341663f01ecfeedc9bf8888))

## [1.0.0](https://github.com/woodleighschool/goodies/compare/auth/v0.2.0...auth/v1.0.0) (2026-09-05)


### ⚠ BREAKING CHANGES

* simplify shared service boundaries ([#10](https://github.com/woodleighschool/goodies/issues/10))

### Features

* simplify shared service boundaries ([#10](https://github.com/woodleighschool/goodies/issues/10)) ([b9f0c2a](https://github.com/woodleighschool/goodies/commit/b9f0c2af22d5b0b0a92bb9758372031baba3a6e9))

## [0.2.0](https://github.com/woodleighschool/goodies/compare/auth/v0.1.0...auth/v0.2.0) (2026-09-03)


### Features

* complete auth and blob lifecycle ownership ([e0024a6](https://github.com/woodleighschool/goodies/commit/e0024a656a81c3be640ec27920ea032e9b7f0530))

## 0.1.0 (2026-09-02)


### Features

* extract shared authentication and resource permissions ([e0cdd24](https://github.com/woodleighschool/goodies/commit/e0cdd24ab6fcb770a69ee48fa87eacfff7673dd4))
