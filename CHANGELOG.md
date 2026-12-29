# Changelog

## 6.2.4 (2026-12-29)

### 🎯 Core

- 🐛 **Multipart and form key parsing**: Preserve internal spaces in multipart and form array keys, rewrite the key parser, normalize invalid UTF-8 keys, enforce depth limits before UTF-8 normalization, and enforce mount conflict checks. See [PR #345](https://github.com/roadrunner-server/http/pull/345) and [roadrunner#2509](https://github.com/roadrunner-server/roadrunner/issues/2509).
- 📦 **Dependencies**: Update `github.com/roadrunner-server/api-go/v6` to `v6.1.1`, `github.com/roadrunner-server/endure/v2` to `v2.7.3`, `github.com/roadrunner-server/pool/v2` to `v2.1.1`, `github.com/roadrunner-server/events` to `v1.1.1`, and refresh Go module dependencies.

## 6.2.3 (2026-12-23)

### 🎯 Core

- 📦 **Dependencies**: Update `github.com/quic-go/quic-go` to `v0.67.0`, `github.com/roadrunner-server/pool/v2` to `v2.1.0`, `github.com/mholt/acmez/v3` to `v3.2.0`, `golang.org/x/net` to `v0.65.0`, `golang.org/x/crypto` to `v0.62.0`, `golang.org/x/sys` to `v0.51.0`, `golang.org/x/text` to `v0.45.0`, and the Go toolchain to `go1.27.5`.

## 6.2.2 (2026-12-10)

### 🎯 Core

- 🐛 **Form and upload JSON output**: Keep Go `encoding/json` v1 serialization behavior for parsed forms and uploaded file trees so empty maps and slice formatting match PHP expectations.
- 🐛 **OpenTelemetry alignment**: Update semantic conventions to `go.opentelemetry.io/otel/semconv/v1.45.0` and bump `go.opentelemetry.io/contrib/propagators/jaeger` to `v1.48.0`. See [PR #337](https://github.com/roadrunner-server/http/pull/337).
- 📦 **Dependencies**: Update `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` to `v0.73.0` and `github.com/roadrunner-server/goridge/v4` to `v4.0.2`. See [PR #328](https://github.com/roadrunner-server/http/pull/328) and [PR #326](https://github.com/roadrunner-server/http/pull/326).

## 6.2.1 (2026-12-09)

### 🎯 Core

- 🐛 **Worker readiness**: Require at least one idle worker in the `Ready` state for `Ready()` checks, keep `Status()` on active workers, and preserve nil-pool guards. See [PR #329](https://github.com/roadrunner-server/http/pull/329) and [roadrunner#2403](https://github.com/roadrunner-server/roadrunner/issues/2403).

## 6.2.0 (2026-12-06)

### 🎯 Core

- ✨ **Multi-address binding**: Accept either a single listen address string or a list of addresses across `http.address`, `http.ssl.address`, `http.fcgi.address`, and `http.http3.address`, bind and serve all listeners concurrently, and reject mismatched HTTPS redirect ports. See [PR #321](https://github.com/roadrunner-server/http/pull/321) and [roadrunner#2448](https://github.com/roadrunner-server/roadrunner/issues/2448).
- 📦 **Dependencies**: Update `github.com/roadrunner-server/tcplisten` to `v1.7.0`.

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
