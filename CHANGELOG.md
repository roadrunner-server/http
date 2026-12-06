# Changelog

## [6.2.0](https://github.com/roadrunner-server/http/compare/v6.1.3...v6.2.0) (2026-12-06)


### Features

* support multiple listen addresses across http servers ([#321](https://github.com/roadrunner-server/http/issues/321)) ([7494447](https://github.com/roadrunner-server/http/commit/7494447274a7d28652ff5fd10e5d09408f0e9912))

## 6.1.3 (2026-12-02)

### 🎯 Core

- 🐛 **Deterministic form and upload JSON keys**: Sort JSON object keys deterministically when encoding parsed form bodies and uploaded file trees with `encoding/json/v2`. This restores stable key order in PHP for indexed form and upload arrays. See [PR #319](https://github.com/roadrunner-server/http/pull/319) and [roadrunner#2481](https://github.com/roadrunner-server/roadrunner/issues/2481).

## 6.1.2 (2026-12-01)

### 🎯 Core

- 🐛 **Worker readiness**: Treat active workers as ready in `Ready()` checks and guard against a nil pool. See [PR #315](https://github.com/roadrunner-server/http/pull/315) and [roadrunner#2403](https://github.com/roadrunner-server/roadrunner/issues/2403).
- 📦 **Dependencies**: Update `goridge/v4` to `v4.0.1` and `pool/v2` to `v2.0.1`.

## [6.1.1](https://github.com/roadrunner-server/http/compare/v6.1.0...v6.1.1) (2026-11-25)


### Bug Fixes

* **acme:** apply issuer settings and restore certificate renewal ([779fcd5](https://github.com/roadrunner-server/http/commit/779fcd54b792d7ec76cb4e94f48a8cba19ce38e5))
* **acme:** apply issuer settings and restore certificate renewal ([#307](https://github.com/roadrunner-server/http/issues/307)) ([ca3fbb3](https://github.com/roadrunner-server/http/commit/ca3fbb3e17ab15c061ef663d73af1d82259cce2a))
* **handler:** remove multipart temp files when the request fails to parse ([aff007f](https://github.com/roadrunner-server/http/commit/aff007f3475a0503531f1c7567fc285a7259285b))
* **handler:** remove multipart temp files when the request fails to parse ([a4bd7bf](https://github.com/roadrunner-server/http/commit/a4bd7bf92e176a5e225f7d6c9d6d72ba5daf24c5))

## [6.1.0](https://github.com/roadrunner-server/http/compare/v6.0.0...v6.1.0) (2026-10-16)


### Features

* start the HTTP/3 server without experimental mode ([#294](https://github.com/roadrunner-server/http/issues/294)) ([7c30310](https://github.com/roadrunner-server/http/commit/7c30310b80bc84256ad6bd1234eca45e81d136bd))
