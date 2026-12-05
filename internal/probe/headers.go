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

// RuleSecretResponse refuses a response header that can carry a secret.
const RuleSecretResponse Rule = "secret-response"

// secretResponseHeaders cannot be recorded: their values can carry
// credentials, session identifiers or one-time links.
var secretResponseHeaders = map[string]bool{
	"Set-Cookie": true, "Set-Cookie2": true, "Cookie": true,
	"Authorization": true, "Proxy-Authorization": true,
	"Www-Authenticate": true, "Proxy-Authenticate": true,
	"Authentication-Info": true, "Proxy-Authentication-Info": true,
	"Location": true, "Content-Location": true, "Refresh": true, "Link": true,
}

// secretResponseHeader reports whether recording name would risk a secret.
// Besides the fixed list, any name containing token, secret, password, session,
// api-key, cookie, auth, credential or signature is refused.
func secretResponseHeader(name string) (string, bool) {
	if secretResponseHeaders[name] {
		return "its value can carry credentials, a session or a link", true
	}
	l := strings.ToLower(name)
	for _, w := range []string{"token", "secret", "password", "passwd", "session", "api-key", "apikey", "csrf", "xsrf", "jwt", "cookie", "auth", "credential", "signature"} {
		if strings.Contains(l, w) {
			return "its name suggests a secret value", true
		}
	}
	return "", false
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
		if why, bad := secretResponseHeader(n); bad {
			return nil, refuse(RuleSecretResponse, "response header %s cannot be recorded: %s", n, why)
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
