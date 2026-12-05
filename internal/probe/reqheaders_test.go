package probe

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestParseRequestHeadersAccepted(t *testing.T) {
	h, err := ParseRequestHeaders([]string{
		"X-Cache-Debug: 1",
		"fastly-debug:1",
		"Pragma: Akamai-X-Get-Request-Id, akamai-x-serial-no",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := http.Header{
		"X-Cache-Debug": {"1"},
		"Fastly-Debug":  {"1"},
		"Pragma":        {"Akamai-X-Get-Request-Id, akamai-x-serial-no"},
	}
	if !reflect.DeepEqual(h, want) {
		t.Fatalf("got %v, want %v", h, want)
	}
	if h, err := ParseRequestHeaders(nil); err != nil || len(h) != 0 {
		t.Fatalf("no headers: %v, %v", h, err)
	}
}

// Each case must be refused by the named rule, not merely refused.
func TestParseRequestHeadersRefusedByRule(t *testing.T) {
	var tooMany []string
	for i := 0; i <= MaxRequestHeaders; i++ {
		tooMany = append(tooMany, "X-Cache-Debug"+strings.Repeat("a", i)+": 1")
	}
	for _, tc := range []struct {
		name  string
		lines []string
		rule  Rule
	}{
		// Second layer: never sent, even if the allowlist were extended.
		{"host", []string{"Host: evil.example"}, RuleHardRefused},
		{"host lower case", []string{"host: evil.example"}, RuleHardRefused},
		{"content-length", []string{"Content-Length: 0"}, RuleHardRefused},
		{"content-encoding", []string{"Content-Encoding: gzip"}, RuleHardRefused},
		{"connection", []string{"Connection: close"}, RuleHardRefused},
		{"keep-alive", []string{"Keep-Alive: 5"}, RuleHardRefused},
		{"transfer-encoding", []string{"Transfer-Encoding: chunked"}, RuleHardRefused},
		{"te", []string{"TE: trailers"}, RuleHardRefused},
		{"trailer", []string{"Trailer: X-Cache-Debug"}, RuleHardRefused},
		{"upgrade", []string{"Upgrade: websocket"}, RuleHardRefused},
		{"expect", []string{"Expect: 100-continue"}, RuleHardRefused},
		{"cookie", []string{"Cookie: a=b"}, RuleHardRefused},
		{"cookie2", []string{"Cookie2: a=b"}, RuleHardRefused},
		{"authorization", []string{"Authorization: Bearer x"}, RuleHardRefused},
		{"proxy-authorization", []string{"Proxy-Authorization: Basic x"}, RuleHardRefused},
		{"proxy prefix", []string{"Proxy-Connection: keep-alive"}, RuleHardRefused},
		{"proxy prefix other", []string{"proxy-foo: 1"}, RuleHardRefused},
		{"user-agent", []string{"User-Agent: Mozilla/5.0 Safari/537.36"}, RuleHardRefused},
		{"user-agent lower case", []string{"user-agent: x"}, RuleHardRefused},
		{"from with a bot name", []string{"From: googlebot(at)googlebot.com"}, RuleHardRefused},
		{"from without a bot name", []string{"From: ops@example.com"}, RuleHardRefused},
		{"x-forwarded-for", []string{"X-Forwarded-For: 66.249.66.1"}, RuleHardRefused},
		{"forwarded", []string{"Forwarded: for=66.249.66.1"}, RuleHardRefused},
		{"x-real-ip", []string{"X-Real-IP: 66.249.66.1"}, RuleHardRefused},
		{"true-client-ip", []string{"True-Client-IP: 1.2.3.4"}, RuleHardRefused},
		{"cf-connecting-ip", []string{"CF-Connecting-IP: 1.2.3.4"}, RuleHardRefused},
		{"x-client-ip", []string{"X-Client-IP: 1.2.3.4"}, RuleHardRefused},
		{"x-cluster-client-ip", []string{"X-Cluster-Client-IP: 1.2.3.4"}, RuleHardRefused},
		{"fastly-client-ip", []string{"Fastly-Client-IP: 1.2.3.4"}, RuleHardRefused},
		{"x-originating-ip", []string{"X-Originating-IP: 1.2.3.4"}, RuleHardRefused},
		{"client-ip", []string{"Client-IP: 1.2.3.4"}, RuleHardRefused},
		{"via", []string{"Via: 1.1 evil"}, RuleHardRefused},
		{"sec- prefix", []string{"Sec-Fetch-Site: same-origin"}, RuleHardRefused},

		// First layer: not on the allowlist, so never sent. These could change
		// what a CDN caches, or only describe the client.
		{"x-forwarded-host", []string{"X-Forwarded-Host: evil.example"}, RuleNotAllowlisted},
		{"x-forwarded-proto", []string{"X-Forwarded-Proto: http"}, RuleNotAllowlisted},
		{"x-original-url", []string{"X-Original-URL: /admin"}, RuleNotAllowlisted},
		{"x-rewrite-url", []string{"X-Rewrite-URL: /admin"}, RuleNotAllowlisted},
		{"x-http-method-override", []string{"X-HTTP-Method-Override: DELETE"}, RuleNotAllowlisted},
		{"range", []string{"Range: bytes=0-10"}, RuleNotAllowlisted},
		{"accept-encoding", []string{"Accept-Encoding: identity"}, RuleNotAllowlisted},
		{"accept", []string{"Accept: application/json"}, RuleNotAllowlisted},
		{"accept-language", []string{"Accept-Language: fr-FR"}, RuleNotAllowlisted},
		{"cache-control", []string{"Cache-Control: no-cache"}, RuleNotAllowlisted},
		{"if-none-match", []string{"If-None-Match: abc"}, RuleNotAllowlisted},
		{"vary-driving custom", []string{"X-Device: mobile"}, RuleNotAllowlisted},
		{"unknown debug name", []string{"X-Test: 1"}, RuleNotAllowlisted},

		// Values.
		{"pragma no-cache", []string{"Pragma: no-cache"}, RulePragmaValue},
		{"pragma mixed with a non-akamai token", []string{"Pragma: akamai-x-cache-on, no-cache"}, RulePragmaValue},
		{"pragma empty", []string{"Pragma:"}, RulePragmaValue},
		{"googlebot value", []string{"X-Cache-Debug: Googlebot/2.1"}, RuleCrawlerValue},
		{"bingbot value", []string{"X-Cache-Debug: Mozilla/5.0 (compatible; bingbot/2.0)"}, RuleCrawlerValue},
		{"googlebot mixed case", []string{"Fastly-Debug: GoOgLeBoT"}, RuleCrawlerValue},
		{"duckduckbot value", []string{"X-Cache-Debug: DuckDuckBot/1.1"}, RuleCrawlerValue},
		{"newline in value", []string{"X-Cache-Debug: a\r\nX-Evil: 1"}, RuleBadValue},
		{"NUL in value", []string{"X-Cache-Debug: a\x00b"}, RuleBadValue},
		{"DEL in value", []string{"X-Cache-Debug: a\x7fb"}, RuleBadValue},
		{"value too long", []string{"X-Cache-Debug: " + strings.Repeat("a", MaxHeaderValueLen+1)}, RuleValueTooLong},

		// Shape.
		{"no colon", []string{"X-Cache-Debug"}, RuleMalformed},
		{"empty name", []string{": value"}, RuleBadName},
		{"space in name", []string{"X Bad: 1"}, RuleBadName},
		{"name with control", []string{"X-Bad\r\nX-Evil: 1"}, RuleBadName},
		{"name too long", []string{strings.Repeat("a", MaxHeaderNameLen+1) + ": 1"}, RuleBadName},
		{"duplicate", []string{"X-Cache-Debug: 1", "x-cache-debug: 2"}, RuleDuplicate},
		{"too many", tooMany, RuleTooMany},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := ParseRequestHeaders(tc.lines)
			if err == nil {
				t.Fatalf("accepted %q -> %v", tc.lines, h)
			}
			if got := RuleOf(err); got != tc.rule {
				t.Fatalf("refused by %q (%v), want %q", got, err, tc.rule)
			}
		})
	}
}

// A header that changes the cached representation must be refused even if a
// caller hands the prober headers directly.
func TestNewAppliesTheSameRules(t *testing.T) {
	for name, tc := range map[string]struct {
		h    http.Header
		rule Rule
	}{
		"user-agent":    {http.Header{"User-Agent": {"x"}}, RuleHardRefused},
		"range":         {http.Header{"Range": {"bytes=0-1"}}, RuleNotAllowlisted},
		"non-canonical": {http.Header{"x-cache-debug": {"1"}}, RuleNotCanonical},
		"two values":    {http.Header{"X-Cache-Debug": {"1", "2"}}, RuleBadValue},
	} {
		_, err := New(Config{Headers: tc.h}, nil)
		if RuleOf(err) != tc.rule {
			t.Errorf("%s: rule %q (%v), want %q", name, RuleOf(err), err, tc.rule)
		}
	}
}

func TestRequestHeaderLimitsAreInclusive(t *testing.T) {
	// Only three names are allowlisted, so widen the list for the count limit.
	// A local allowlist is passed in, so no package-level state is touched.
	wide := map[string]func(string) bool{}
	for i := 0; i < MaxRequestHeaders+1; i++ {
		wide["X-Cache-Debug"+strings.Repeat("a", i)] = nil
	}
	atLimit, over := http.Header{}, http.Header{}
	for name := range wide {
		over[name] = []string{"1"}
		if len(atLimit) < MaxRequestHeaders {
			atLimit[name] = []string{"1"}
		}
	}
	if err := checkRequestHeadersWith(atLimit, wide); err != nil {
		t.Fatalf("%d headers should pass: %v", MaxRequestHeaders, err)
	}
	if err := checkRequestHeadersWith(over, wide); RuleOf(err) != RuleTooMany {
		t.Fatalf("one over the limit: %v", err)
	}
	if _, err := ParseRequestHeaders([]string{"X-Cache-Debug: " + strings.Repeat("a", MaxHeaderValueLen)}); err != nil {
		t.Fatalf("a value of %d bytes should pass: %v", MaxHeaderValueLen, err)
	}
}

// An error may name a header but must never repeat a value, because a
// mistyped secret would end up in a log.
func TestParseRequestHeadersErrorsNeverEchoValues(t *testing.T) {
	const secret = "s3cr3t-token-value"
	for _, line := range []string{
		secret,                                          // no colon: the whole line may be a secret
		"Authorization: " + secret,                      // hard refused
		"Cookie: session=" + secret,                     // hard refused
		"X-Forwarded-Host: " + secret,                   // not allowlisted
		"X-Cache-Debug: googlebot " + secret,            // crawler value
		"X-Cache-Debug: " + secret + "\r\nX-Ev",         // control characters
		"X-Cache-Debug: " + strings.Repeat(secret, 100), // too long
		"Pragma: " + secret,                             // pragma value
		secret + " bad name: 1",                         // invalid name
	} {
		_, err := ParseRequestHeaders([]string{line})
		if err == nil {
			t.Fatalf("accepted %q", line)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error for %.40q repeats the value: %v", line, err)
		}
	}
}

func TestPragmaValueKeepsSitewarmTokens(t *testing.T) {
	const base = "akamai-x-cache-on, akamai-x-get-cache-key"
	if got := pragmaValue(nil, base); got != base {
		t.Errorf("no extra: %q", got)
	}
	got := pragmaValue(http.Header{"Pragma": {"akamai-x-get-request-id, akamai-x-cache-on"}}, base)
	if got != base+", akamai-x-get-request-id" {
		t.Errorf("merged: %q", got)
	}
	// De-duplication ignores case, also among the extra tokens themselves.
	got = pragmaValue(http.Header{"Pragma": {"AKAMAI-X-CACHE-ON, akamai-x-get-request-id, AKAMAI-X-GET-REQUEST-ID"}}, base)
	if got != base+", akamai-x-get-request-id" {
		t.Errorf("case-insensitive merge: %q", got)
	}
}

// The name-length limit is checked by the name validator; the allowlist makes
// it unreachable through ParseRequestHeaders.
func TestHeaderNameLengthBoundary(t *testing.T) {
	ok := strings.Repeat("a", MaxHeaderNameLen)
	if !validName(ok) {
		t.Errorf("a name of %d bytes should be valid", MaxHeaderNameLen)
	}
	h := http.Header{http.CanonicalHeaderKey(ok): {"1"}}
	if RuleOf(checkRequestHeaders(h)) != RuleNotAllowlisted {
		t.Errorf("a %d byte name passes the length check and reaches the allowlist", MaxHeaderNameLen)
	}
	over := http.Header{http.CanonicalHeaderKey(strings.Repeat("a", MaxHeaderNameLen+1)): {"1"}}
	if got := RuleOf(checkRequestHeaders(over)); got != RuleBadName {
		t.Errorf("%d bytes: rule %q, want %q", MaxHeaderNameLen+1, got, RuleBadName)
	}
}
