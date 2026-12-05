package probe

import (
	"fmt"
	"net/http"
	"strings"
)

// validName reports whether s is an RFC 9110 token, the form of a header name.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validValue reports whether s can be sent as a header value: no control
// characters but tab, which also rules out CR, LF and NUL.
func validValue(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

// Request methods a run can probe with.
const (
	MethodGet  = http.MethodGet
	MethodHead = http.MethodHead
)

// Limits for operator-chosen headers.
const (
	// MaxRequestHeaders is how many extra request headers a run may send.
	MaxRequestHeaders = 10
	// MaxHeaderNameLen bounds the name of any header named by the operator.
	MaxHeaderNameLen = 64
	// MaxHeaderValueLen bounds the value of an extra request header.
	MaxHeaderValueLen = 512
	// MaxResponseHeaders is how many response headers a run may record.
	MaxResponseHeaders = 10
	// MaxCapturedValueLen bounds a recorded response header value.
	MaxCapturedValueLen = 256
)

// NormalizeMethod returns MethodGet or MethodHead for a case-insensitive
// "get" or "head". An empty value means GET.
func NormalizeMethod(s string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", MethodGet:
		return MethodGet, nil
	case MethodHead:
		return MethodHead, nil
	}
	return "", fmt.Errorf("method must be get or head, got %q", s)
}

// refusedRequestHeaders are never sent. They are hop-by-hop, framing,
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
	"Pragma":              "set by sitewarm to read CDN cache headers",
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

// refusedResponseHeaders hold secrets; their values never enter a report.
var refusedResponseHeaders = map[string]bool{
	"Set-Cookie": true, "Set-Cookie2": true, "Cookie": true,
	"Authorization": true, "Proxy-Authorization": true,
}

func refusedRequestName(name string) (string, bool) {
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
// value, so a mistyped secret does not reach a log.
func ParseRequestHeaders(lines []string) (http.Header, error) {
	h := http.Header{}
	for i, line := range lines {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("header #%d must look like 'Name: value'", i+1)
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if len(name) > MaxHeaderNameLen || !validName(name) {
			return nil, fmt.Errorf("header #%d: the name is empty, too long (max %d bytes) or not a valid header name", i+1, MaxHeaderNameLen)
		}
		name = http.CanonicalHeaderKey(name)
		if _, dup := h[name]; dup {
			return nil, fmt.Errorf("header %s is given more than once", name)
		}
		h[name] = []string{value}
	}
	if err := checkRequestHeaders(h); err != nil {
		return nil, err
	}
	return h, nil
}

// checkRequestHeaders applies every rule to already-parsed headers.
func checkRequestHeaders(h http.Header) error {
	if len(h) > MaxRequestHeaders {
		return fmt.Errorf("at most %d extra request headers are allowed, got %d", MaxRequestHeaders, len(h))
	}
	for name, vals := range h {
		if http.CanonicalHeaderKey(name) != name {
			return fmt.Errorf("header %s: name is not in canonical form", name)
		}
		if len(name) > MaxHeaderNameLen || !validName(name) {
			return fmt.Errorf("a header name is too long (max %d bytes) or invalid", MaxHeaderNameLen)
		}
		if why, bad := refusedRequestName(name); bad {
			return fmt.Errorf("header %s is not allowed: %s", name, why)
		}
		if len(vals) != 1 {
			return fmt.Errorf("header %s must have exactly one value", name)
		}
		v := vals[0]
		if len(v) > MaxHeaderValueLen {
			return fmt.Errorf("header %s: value is longer than %d bytes", name, MaxHeaderValueLen)
		}
		if !validValue(v) {
			return fmt.Errorf("header %s: value has characters that are not allowed in a header", name)
		}
		lv := strings.ToLower(v)
		for _, t := range botTokens {
			if strings.Contains(lv, t) {
				return fmt.Errorf("header %s: the value would identify the request as a crawler; sitewarm never impersonates a search engine", name)
			}
		}
	}
	return nil
}

// ParseResponseHeaderNames validates the names of response headers to record
// and returns them in canonical form, in the order given.
func ParseResponseHeaderNames(names []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for i, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if len(n) > MaxHeaderNameLen || !validName(n) {
			return nil, fmt.Errorf("response header #%d: the name is too long (max %d bytes) or not a valid header name", i+1, MaxHeaderNameLen)
		}
		n = http.CanonicalHeaderKey(n)
		if refusedResponseHeaders[n] {
			return nil, fmt.Errorf("response header %s cannot be recorded: its value is a secret", n)
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) > MaxResponseHeaders {
		return nil, fmt.Errorf("at most %d response headers can be recorded, got %d", MaxResponseHeaders, len(out))
	}
	return out, nil
}

// CaptureHeaders returns the values of the named response headers that are
// present, joined with ", ", control characters replaced by spaces and cut to
// MaxCapturedValueLen bytes (on a character boundary, with "..." marking the
// cut). It returns nil when none is present.
func CaptureHeaders(h http.Header, names []string) map[string]string {
	var out map[string]string
	for _, n := range names {
		vals := h.Values(n)
		if len(vals) == 0 {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[n] = capValue(strings.Join(vals, ", "))
	}
	return out
}

func capValue(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) <= MaxCapturedValueLen {
		return s
	}
	cut := MaxCapturedValueLen - 3
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "..."
}
