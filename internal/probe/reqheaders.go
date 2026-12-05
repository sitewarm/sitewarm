package probe

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// Rule names the rule that refused a header, so callers and tests can tell
// refusals apart.
type Rule string

// Rules that can refuse an extra request header.
const (
	RuleMalformed      Rule = "malformed"       // not 'Name: value'
	RuleBadName        Rule = "bad-name"        // empty, too long or not a token
	RuleDuplicate      Rule = "duplicate"       // the same name twice
	RuleTooMany        Rule = "too-many"        // over MaxRequestHeaders
	RuleHardRefused    Rule = "hard-refused"    // hop-by-hop, credential, identity or address header
	RuleNotAllowlisted Rule = "not-allowlisted" // not a diagnostic header
	RuleBadValue       Rule = "bad-value"       // control characters
	RuleValueTooLong   Rule = "value-too-long"  // over MaxHeaderValueLen
	RuleCrawlerValue   Rule = "crawler-value"   // names a search engine or crawler
	RulePragmaValue    Rule = "pragma-value"    // Pragma outside the Akamai debug tokens
	RuleNotCanonical   Rule = "not-canonical"   // a non-canonical name reached the prober
)

// HeaderError is a refused header. Its message names the header and the rule
// but never repeats a value.
type HeaderError struct {
	Rule Rule
	Msg  string
}

func (e *HeaderError) Error() string { return e.Msg }

func refuse(r Rule, format string, a ...any) error {
	return &HeaderError{Rule: r, Msg: fmt.Sprintf(format, a...)}
}

// RuleOf returns the rule behind err, or "" when err is not a HeaderError.
func RuleOf(err error) Rule {
	var he *HeaderError
	if errors.As(err, &he) {
		return he.Rule
	}
	return ""
}

// allowedRequestHeaders is the allowlist: the only extra request headers a
// run may send. Each exists only to ask a CDN or cache for debug output, so
// none changes the cached representation and a GET that warms with it cannot
// poison the cache. Range, Accept, Accept-Encoding, Accept-Language,
// Cache-Control, If-* and the X-Forwarded-*, X-Original-URL, X-Rewrite-URL
// and method-override families are therefore absent on purpose.
//
// To extend it, add the header name in canonical form and, when its value has
// a fixed vocabulary, a validator (nil accepts any value that passes the
// generic checks). Add a test case in headers_test.go for the new name.
var allowedRequestHeaders = map[string]func(value string) bool{
	"Pragma":        validPragma,
	"Fastly-Debug":  nil,
	"X-Cache-Debug": nil,
}

// akamaiDebugPragmas are the Pragma tokens Akamai documents for returning
// cache debug headers. sitewarm already sends the first two on every request.
var akamaiDebugPragmas = []string{
	"akamai-x-cache-on", "akamai-x-cache-remote-on", "akamai-x-get-cache-key",
	"akamai-x-get-true-cache-key", "akamai-x-check-cacheable",
	"akamai-x-get-request-id", "akamai-x-serial-no", "akamai-x-get-extracted-values",
	"akamai-x-feo-trace",
}

func validPragma(v string) bool {
	n := 0
	for _, tok := range strings.Split(v, ",") {
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok == "" {
			continue
		}
		if !slices.Contains(akamaiDebugPragmas, tok) {
			return false
		}
		n++
	}
	return n > 0
}

// refusedRequestHeaders is the second layer: even if the allowlist is
// extended by mistake, these are never sent. They are hop-by-hop, framing,
// credential or client-identity headers; the User-Agent is the honest one of
// the profile, and nothing may make a request look like a search engine bot
// or come from another address.
var refusedRequestHeaders = map[string]string{
	"Host":                "hop-by-hop or framing header",
	"Content-Length":      "hop-by-hop or framing header",
	"Content-Encoding":    "hop-by-hop or framing header",
	"Connection":          "hop-by-hop or framing header",
	"Keep-Alive":          "hop-by-hop or framing header",
	"Transfer-Encoding":   "hop-by-hop or framing header",
	"Te":                  "hop-by-hop or framing header",
	"Trailer":             "hop-by-hop or framing header",
	"Upgrade":             "hop-by-hop or framing header",
	"Expect":              "hop-by-hop or framing header",
	"Cookie":              "credential header (cookies have their own opt-in)",
	"Cookie2":             "credential header (cookies have their own opt-in)",
	"Authorization":       "credential header",
	"Proxy-Authorization": "credential header",
	"User-Agent":          "the User-Agent is fixed and honest",
	"From":                "identifies a crawler operator",
	"Forwarded":           "would spoof the client address",
	"X-Forwarded-For":     "would spoof the client address",
	"X-Real-Ip":           "would spoof the client address",
	"True-Client-Ip":      "would spoof the client address",
	"Cf-Connecting-Ip":    "would spoof the client address",
	"X-Client-Ip":         "would spoof the client address",
	"X-Cluster-Client-Ip": "would spoof the client address",
	"Fastly-Client-Ip":    "would spoof the client address",
	"X-Originating-Ip":    "would spoof the client address",
	"Client-Ip":           "would spoof the client address",
	"Via":                 "would spoof a proxy chain",
}

// botTokens in a header value would pass the request off as a search engine
// or another well-known crawler.
var botTokens = []string{
	"googlebot", "google-inspectiontool", "googleother", "adsbot-google",
	"mediapartners-google", "storebot-google", "apis-google", "bingbot",
	"bingpreview", "msnbot", "slurp", "duckduckbot", "baiduspider",
	"yandexbot", "yandex.com/bots", "applebot", "petalbot", "sogou",
	"seznambot", "naverbot", "yeti/", "facebookexternalhit", "gptbot",
	"claudebot", "ccbot",
}

func hardRefused(name string) (string, bool) {
	if why, ok := refusedRequestHeaders[name]; ok {
		return why, true
	}
	switch {
	case strings.HasPrefix(name, "Proxy-"):
		return "hop-by-hop or proxy header", true
	case strings.HasPrefix(name, "Sec-"):
		return "browser-controlled header set by the profile", true
	}
	return "", false
}

// ParseRequestHeaders parses "Name: value" lines into extra request
// headers. Error messages name headers and positions but never repeat a
// value, so a mistyped secret does not reach a log. Errors are *HeaderError.
func ParseRequestHeaders(lines []string) (http.Header, error) {
	h := http.Header{}
	for i, line := range lines {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, refuse(RuleMalformed, "header #%d must look like 'Name: value'", i+1)
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if len(name) > MaxHeaderNameLen || !validName(name) {
			return nil, refuse(RuleBadName, "header #%d: the name is empty, too long (max %d bytes) or not a valid header name", i+1, MaxHeaderNameLen)
		}
		name = http.CanonicalHeaderKey(name)
		if _, dup := h[name]; dup {
			return nil, refuse(RuleDuplicate, "header %s is given more than once", name)
		}
		h[name] = []string{value}
	}
	if err := checkRequestHeaders(h); err != nil {
		return nil, err
	}
	return h, nil
}

// checkRequestHeaders applies every rule to already-parsed headers, in a
// fixed order of names so the error does not depend on map order.
func checkRequestHeaders(h http.Header) error {
	return checkRequestHeadersWith(h, allowedRequestHeaders)
}

// checkRequestHeadersWith is checkRequestHeaders against a given allowlist,
// so tests can exercise the limits without touching the package-level list.
func checkRequestHeadersWith(h http.Header, allowed map[string]func(string) bool) error {
	if len(h) > MaxRequestHeaders {
		return refuse(RuleTooMany, "at most %d extra request headers are allowed, got %d", MaxRequestHeaders, len(h))
	}
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		vals := h[name]
		if http.CanonicalHeaderKey(name) != name {
			return refuse(RuleNotCanonical, "header %s: name is not in canonical form", name)
		}
		if len(name) > MaxHeaderNameLen || !validName(name) {
			return refuse(RuleBadName, "a header name is too long (max %d bytes) or invalid", MaxHeaderNameLen)
		}
		if why, bad := hardRefused(name); bad {
			return refuse(RuleHardRefused, "header %s is never sent: %s", name, why)
		}
		check, ok := allowed[name]
		if !ok {
			return refuse(RuleNotAllowlisted, "header %s is not allowed: only diagnostic cache-debug headers can be sent (%s)", name, strings.Join(allowedNames(allowed), ", "))
		}
		if len(vals) != 1 {
			return refuse(RuleBadValue, "header %s must have exactly one value", name)
		}
		v := vals[0]
		if len(v) > MaxHeaderValueLen {
			return refuse(RuleValueTooLong, "header %s: value is longer than %d bytes", name, MaxHeaderValueLen)
		}
		if !validValue(v) {
			return refuse(RuleBadValue, "header %s: value has characters that are not allowed in a header", name)
		}
		lv := strings.ToLower(v)
		for _, t := range botTokens {
			if strings.Contains(lv, t) {
				return refuse(RuleCrawlerValue, "header %s: the value would identify the request as a crawler; sitewarm never impersonates a search engine", name)
			}
		}
		if check != nil && !check(v) {
			return refuse(RulePragmaValue, "header %s: the value is not one of the accepted debug values", name)
		}
	}
	return nil
}

func allowedNames(allowed map[string]func(string) bool) []string {
	names := make([]string, 0, len(allowed))
	for n := range allowed {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// pragmaValue is the Pragma sent on a request: the Akamai tokens sitewarm
// always sends, plus any extra debug tokens the operator asked for.
func pragmaValue(extra http.Header, base string) string {
	vals := extra["Pragma"]
	if len(vals) == 0 {
		return base
	}
	out := []string{base}
	have := map[string]bool{}
	for _, tok := range strings.Split(base, ",") {
		have[strings.ToLower(strings.TrimSpace(tok))] = true
	}
	for _, tok := range strings.Split(vals[0], ",") {
		tok = strings.TrimSpace(tok)
		if k := strings.ToLower(tok); tok != "" && !have[k] {
			have[k] = true
			out = append(out, tok)
		}
	}
	return strings.Join(out, ", ")
}
