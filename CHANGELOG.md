# Changelog

All notable changes to sitewarm are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). The Go packages under `pkg/` are
the public API.

## [Unreleased]

### Fixed

- A `redirect-error` (a loop, more than 5 hops or a hop to another host) that
  is not in `--fail-on` is now reported as a warning, like `miss`, `bypass`
  and `stale`: the row is marked `!`, the `note:` line counts it, the result
  has `warned` and the verdict reads `passed with warnings: ... cache not
  verified for them`. Since 1.1.1 took `redirect-error` out of the default
  `--fail-on`, such a run passed with the verdict `cache verified`, although
  no cache state was observed. The exit code does not change, and a
  `--fail-on` that includes `redirect-error` behaves as before.

## [1.1.1] - 2026-12-27

> **Note: use v1.1.1, not v1.1.0.** The tag `v1.1.0` was created on the wrong
> commit (it contains the same code as the 1.0.x line at `2307da1`, not the
> changes listed below). It is retracted in `go.mod`.

All changes to the JSON report are additive (the one change of default is under
"Changed"): existing fields keep their name,
type and meaning, and the new ones are optional or have a zero value.

### Changed

- **Behavior change: the default `--fail-on` is now `client-error,error,incomplete,noindex`**
  (Go: `DefaultFailOn`). It was
  `miss,client-error,error,incomplete,noindex,redirect-error`. A run now turns
  red only for real breakage: a 5xx, timeout or network error (`error`), a 4xx
  (`client-error`), a `noindex` page, or a run that did not finish (`incomplete`). A cache problem
  (`miss`, `bypass`, `stale`) is a warning and no longer changes the exit code,
  and `redirect-error` no longer fails by default. CI that
  relied on the old default to fail on a cache miss or a redirect error now passes. To
  restore the old behavior pass
  `--fail-on miss,client-error,error,incomplete,noindex,redirect-error`, or in
  Go set `Options.FailOn = sitewarm.StrictFailOn` (new constant, the old
  default). An explicit `--fail-on` is honored exactly as before: same exit
  code, `failed` flags and `settings.fail_on`.
- `robots.txt` is requested once per host, and a warning about it is printed
  once, even when many URLs of that host are checked at the same time.
- `robots.txt` rules match after percent-encoding normalisation (RFC 9309), so
  `/a%7Eb` and `/a~b` are the same path. A rule never ranks lower than it did
  before; some paths that a rule written in another spelling used to miss are
  now skipped as disallowed.

### Added

- Each entry in the JSON report has `canonical` (the canonical URL of the
  page, when it has one) and `warmed` (whether the measurement came after the
  URL had been requested before, or was already a `HIT`). Existing fields are
  unchanged. In Go, `Result` entries have `Canonical` and `Warmed`.
- With `--from-sitemap`, each entry in the JSON report has an optional
  `lastmod`: the `<lastmod>` of the URL as written in the sitemap. It is left
  out when the sitemap has none or the value is not a W3C datetime, and it
  never changes a state or the verdict. The existing fields are unchanged.
  In Go, `Result` entries have a `LastMod` string.
- Each entry in the JSON report has an optional `set_cookie_names`: the names
  of the cookies the response set (the text before the first `=` of each
  `Set-Cookie` header), at most 10, each at most 64 bytes, once each, in
  header order. Values and attributes are never read into the report. It is
  left out when there are none; `set_cookie` keeps its meaning and the
  existing fields are unchanged. In Go, `Result` entries have a
  `SetCookieNames` slice.
- `sitewarm scan` prints a one-line notice on stderr when a newer release
  exists. It is off in CI, when stderr is not a terminal and with
  `SITEWARM_NO_UPDATE_CHECK=1` or `--no-update-check`; it never installs
  anything, never delays a run and caches the answer for 24 hours. See
  "Update notice" in the README for what the request sends.
- Cache problems that do not fail the run are reported as warnings: the table
  marks the row `!`, a `note:` line counts them, and the JSON report has the
  optional `warned` on each such result and `warned` in `summary` (both left
  out when zero; existing fields and the schema are unchanged). The verdict of
  such a run reads `passed with warnings: ... cache not verified for them`
  instead of `cache verified`. This also applies to any `--fail-on` value that
  leaves `miss`, `bypass` or `stale` out. In Go, `Entry` has `Warned` and
  `Summary` has `Warned`.
- `--method head` (Go: `Options.Method`) probes with HEAD instead of GET. It is
  labelled as a diagnostic everywhere (table, stderr, `warnings`, `verdict`):
  HEAD does not warm caches, so `warmed` is always `false` and a pass never says
  the cache was verified. A server that answers HEAD with `405` or `501` is
  reported per URL as `client-error`, without retries and without falling back
  to GET.
- `--header 'Name: value'` (repeatable; Go: `Options.Headers`) sends extra
  request headers, limited to an allowlist of cache debug headers
  (`Fastly-Debug`, `X-Cache-Debug`, Akamai debug `Pragma` tokens) so a warming
  request cannot poison a cache. Everything else is refused, and hop-by-hop,
  credential, `User-Agent`, client-address and crawler-impersonating headers
  are refused again by a second layer. Count and size are capped. Only header
  names are reported, never values.
- `--response-header Name` (repeatable; Go: `Options.ResponseHeaders`) records
  the named response headers per result in the new optional `response_headers`
  field, each value cut to 256 bytes.
- The JSON report has optional `method` in `settings` and in each result, and
  optional `request_headers` and `response_headers` in `settings`. They are
  additive: existing fields are unchanged, and the report carries no schema
  version, so none changes. In Go, `Result` entries have `Method` and
  `ResponseHeaders`, and `Result.Settings` has `Method`, `RequestHeaders` and
  `ResponseHeaders`.
- A tagged release publishes a Homebrew cask to `sitewarm/homebrew-tap`, so
  macOS users can install with `brew install sitewarm/tap/sitewarm`. The cask
  removes the quarantine mark from the `sitewarm` binary only; the binary is not
  signed or notarized yet. Pre-release tags are not published to Homebrew.

## [1.0.2] - 2026-10-24

### Fixed

- `sitewarm --version` and the `sitewarm/<version>` User-Agent token now show
  the real version for a binary installed with
  `go install github.com/sitewarm/sitewarm/cmd/sitewarm@vX.Y.Z`. They used to
  show `dev`. Release archives are unchanged.

### Security

- The frozen Python code under `legacy/` now pins `certifi` 2026.10.19
  (the previous pin was affected by a compromised-intermediate CA advisory).
  The Go CLI and `pkg/` are not affected.

## [1.0.1] - 2026-10-24

### Changed

- The Go module path is now `github.com/sitewarm/sitewarm` (the repository
  moved from `clarivo-co/sitewarm`). Import
  `github.com/sitewarm/sitewarm/pkg/sitewarm` and install with
  `go install github.com/sitewarm/sitewarm/cmd/sitewarm@latest`. The API of
  `pkg/sitewarm` and the behavior of the CLI are unchanged.

## [1.0.0] - 2026-10-22

First stable release of the Go rewrite. The original Python sitemap crawler
is frozen at tag [`v0-python`](https://github.com/sitewarm/sitewarm/tree/v0-python).

### Added

- `sitewarm scan`: warms your top pages through the CDN after a deploy and
  verifies the cache state per URL and browser profile (desktop and mobile)
  on Cloudflare, Vercel, CloudFront, Fastly and Akamai.
- `--top-from` to read a prioritised CSV of URLs or paths, and
  `--from-sitemap` to read a sitemap (indexes, nested indexes and `.gz`
  included) filtered by `robots.txt`.
- `--format` (table, json, csv) and `--report <file>` for a machine-readable
  report, and `--fail-on` to choose which states fail the run.
- Honest requests: a `sitewarm/<version>` token in the User-Agent, global
  rate limit, bounded concurrency, retries of `miss` and `stale` URLs and a
  run timeout. sitewarm never impersonates a crawler.
- Release archives for Linux, macOS and Windows on amd64 and arm64, with
  `checksums.txt`, built by GoReleaser from a tag.
- `scripts/install.sh`, a checksum-verifying installer for Linux and macOS.
- `scripts/t2.sh`, to measure warming against a control group.
- README sections for installation, CI usage and the JSON report schema.

### Fixed

- A run where every result is `unknown` (for example a site with no CDN) no
  longer says the cache is verified. Results skipped by `robots.txt` are not
  counted as requested.

## [1.0.0-rc.1] - 2026-10-21

First tagged release of the Go rewrite, published as a pre-release.
