package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestNormalizeMethod(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		bad      bool
	}{
		{"", "GET", false},
		{"get", "GET", false},
		{"GET", "GET", false},
		{" Head ", "HEAD", false},
		{"head", "HEAD", false},
		{"post", "", true},
		{"options", "", true},
		{"get,head", "", true},
	} {
		got, err := NormalizeMethod(tc.in)
		if (err != nil) != tc.bad || got != tc.want {
			t.Errorf("NormalizeMethod(%q) = %q, %v; want %q, bad=%v", tc.in, got, err, tc.want, tc.bad)
		}
	}
}

func TestParseResponseHeaderNames(t *testing.T) {
	got, err := ParseResponseHeaderNames([]string{"x-cache", " CF-Cache-Status ", "X-Cache", "", "age"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"X-Cache", "Cf-Cache-Status", "Age"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	long := strings.Repeat("a", MaxHeaderNameLen+1)
	var many []string
	for i := 0; i <= MaxResponseHeaders; i++ {
		many = append(many, "X-R"+strings.Repeat("a", i))
	}
	for _, ok := range []string{"Cache-Status", "CF-Cache-Status", "X-Cache", "Age", "X-Served-By", "X-Vercel-Cache"} {
		if _, err := ParseResponseHeaderNames([]string{ok}); err != nil {
			t.Errorf("%s must be recordable: %v", ok, err)
		}
	}
	for _, name := range []string{"Set-Cookie", "Www-Authenticate", "Location", "X-Auth-Token", "X-Amz-Credential", "X-Amz-Signature", "X-Set-Cookie"} {
		_, err := ParseResponseHeaderNames([]string{name})
		if RuleOf(err) != RuleSecretResponse {
			t.Errorf("%s: rule %q, want %q", name, RuleOf(err), RuleSecretResponse)
		}
	}
	for name, in := range map[string][]string{
		"set-cookie":      {"Set-Cookie"},
		"set-cookie lc":   {"set-cookie"},
		"set-cookie2":     {"Set-Cookie2"},
		"cookie":          {"Cookie"},
		"authorization":   {"Authorization"},
		"invalid name":    {"X Bad"},
		"colon in name":   {"X-Bad: 1"},
		"name too long":   {long},
		"too many":        many,
		"control in name": {"X-Ba\r\nd"},

		"www-authenticate":    {"WWW-Authenticate"},
		"proxy-authenticate":  {"Proxy-Authenticate"},
		"authentication-info": {"Authentication-Info"},
		"location":            {"Location"},
		"content-location":    {"Content-Location"},
		"x-auth-token":        {"X-Auth-Token"},
		"x-csrf-token":        {"X-CSRF-Token"},
		"x-session-id":        {"X-Session-Id"},
		"x-api-key":           {"X-Api-Key"},
		"x-amz-credential":    {"X-Amz-Credential"},
		"x-amz-signature":     {"X-Amz-Signature"},
		"x-set-cookie":        {"X-Set-Cookie"},
		"x-forwarded-auth":    {"X-Forwarded-Auth"},
	} {
		if got, err := ParseResponseHeaderNames(in); err == nil {
			t.Errorf("%s: accepted %q -> %v", name, in, got)
		}
	}
}

func TestCaptureHeaders(t *testing.T) {
	h := http.Header{}
	h.Add("X-Cache", "HIT")
	h.Add("X-Cache", "from edge")
	h.Set("Age", "12")
	h.Set("X-Long", strings.Repeat("a", MaxCapturedValueLen+50))
	h.Set("X-Multi", strings.Repeat("é", MaxCapturedValueLen)) // 2 bytes per rune
	h.Set("X-Ctl", "a\x01b\x7fc")

	got := CaptureHeaders(h, []string{"X-Cache", "Age", "X-Absent", "X-Long", "X-Multi", "X-Ctl"})
	if got["X-Cache"] != "HIT, from edge" || got["Age"] != "12" {
		t.Errorf("plain values: %v", got)
	}
	if _, ok := got["X-Absent"]; ok {
		t.Error("an absent header must not be recorded")
	}
	if l := got["X-Long"]; len(l) != MaxCapturedValueLen || !strings.HasSuffix(l, "...") {
		t.Errorf("long value: %d bytes, %q", len(l), l[len(l)-5:])
	}
	if l := got["X-Multi"]; len(l) > MaxCapturedValueLen || !strings.HasSuffix(l, "...") || strings.ContainsRune(l, '�') {
		t.Errorf("multi-byte value cut inside a character: %d bytes", len(l))
	}
	if got["X-Ctl"] != "a b c" {
		t.Errorf("control characters: %q", got["X-Ctl"])
	}
	if CaptureHeaders(h, nil) != nil || CaptureHeaders(h, []string{"X-Absent"}) != nil {
		t.Error("nothing to record must return nil")
	}
	// Exactly at the cap: kept whole.
	h.Set("X-Exact", strings.Repeat("b", MaxCapturedValueLen))
	if v := CaptureHeaders(h, []string{"X-Exact"})["X-Exact"]; len(v) != MaxCapturedValueLen || strings.HasSuffix(v, "...") {
		t.Errorf("a value at the cap must be kept whole, got %d bytes", len(v))
	}
}

func TestNewRejectsBadMethodAndHeaders(t *testing.T) {
	if _, err := New(Config{Method: "post"}, nil); err == nil {
		t.Error("method post accepted")
	}
	if _, err := New(Config{Headers: http.Header{"User-Agent": {"x"}}}, nil); err == nil {
		t.Error("User-Agent accepted by New")
	}
	if _, err := New(Config{Headers: http.Header{"x-lower": {"x"}}}, nil); err == nil {
		t.Error("non-canonical header name accepted by New")
	}
}

type seenRequest struct {
	method string
	header http.Header
}

func recordingServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, func() []seenRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, seenRequest{r.Method, r.Header.Clone()})
		mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []seenRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]seenRequest(nil), seen...)
	}
}

func TestDoSendsConfiguredMethod(t *testing.T) {
	for _, tc := range []struct{ cfg, want string }{
		{"", "GET"}, {"get", "GET"}, {"HEAD", "HEAD"}, {"head", "HEAD"},
	} {
		srv, seen := recordingServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html><head></head><body></body></html>"))
		})
		p := newProber(t, Config{Method: tc.cfg}, desktop)
		obs := p.Do(context.Background(), srv.URL+"/a", desktop)
		if obs.Err != nil || obs.Status != 200 || obs.Method != tc.want {
			t.Fatalf("method %q: %+v", tc.cfg, obs)
		}
		if got := seen(); len(got) != 1 || got[0].method != tc.want {
			t.Fatalf("method %q: server saw %v", tc.cfg, got)
		}
	}
}

func TestDoHeadFollowsRedirectsWithHead(t *testing.T) {
	srv, seen := recordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
		}
	})
	p := newProber(t, Config{Method: "head"}, desktop)
	obs := p.Do(context.Background(), srv.URL+"/old", desktop)
	if obs.Err != nil || obs.Status != 200 || len(obs.Redirects) != 1 {
		t.Fatalf("%+v", obs)
	}
	for _, s := range seen() {
		if s.method != "HEAD" {
			t.Errorf("a hop used %s", s.method)
		}
	}
}

func TestDoHeadReadsNoIndexOnlyFromHeader(t *testing.T) {
	srv, _ := recordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/noindex" {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
	})
	p := newProber(t, Config{Method: "head"}, desktop)
	if obs := p.Do(context.Background(), srv.URL+"/noindex", desktop); obs.Indexability != NoIndex {
		t.Errorf("X-Robots-Tag noindex over HEAD: %q", obs.Indexability)
	}
	// With no body, nothing is claimed about indexability.
	if obs := p.Do(context.Background(), srv.URL+"/plain", desktop); obs.Indexability != "" {
		t.Errorf("HEAD must not claim indexability, got %q", obs.Indexability)
	}
}

func TestDoSendsExtraHeadersAndKeepsHonestUserAgent(t *testing.T) {
	srv, seen := recordingServer(t, func(http.ResponseWriter, *http.Request) {})
	extra, err := ParseRequestHeaders([]string{"X-Cache-Debug: 1", "Fastly-Debug: 1"})
	if err != nil {
		t.Fatal(err)
	}
	p := newProber(t, Config{Headers: extra}, desktop)
	p.Do(context.Background(), srv.URL+"/a", desktop)
	got := seen()
	if len(got) != 1 {
		t.Fatalf("saw %d requests", len(got))
	}
	h := got[0].header
	if h.Get("X-Cache-Debug") != "1" || h.Get("Fastly-Debug") != "1" {
		t.Errorf("extra headers missing: %v", h)
	}
	if ua := h.Get("User-Agent"); ua != desktop.Header.Get("User-Agent") || !strings.Contains(ua, "sitewarm/test (+"+RepoURL+")") {
		t.Errorf("User-Agent changed: %q", ua)
	}
	if h.Get("Pragma") == "" {
		t.Error("Pragma for Akamai debug headers was lost")
	}
	// Even a Prober whose extra headers were forced past validation keeps the
	// honest User-Agent.
	forced := newProber(t, Config{}, desktop)
	forced.extra = http.Header{"User-Agent": {"Googlebot/2.1"}}
	forced.Do(context.Background(), srv.URL+"/b", desktop)
	if ua := seen()[1].header.Get("User-Agent"); ua != desktop.Header.Get("User-Agent") {
		t.Errorf("User-Agent override reached the wire: %q", ua)
	}
}

func TestProberDoesNotShareExtraHeadersWithCaller(t *testing.T) {
	srv, seen := recordingServer(t, func(http.ResponseWriter, *http.Request) {})
	extra := http.Header{"X-Cache-Debug": {"1"}}
	p := newProber(t, Config{Headers: extra}, desktop)
	extra.Set("X-Cache-Debug", "changed")
	p.Do(context.Background(), srv.URL+"/a", desktop)
	if got := seen()[0].header.Get("X-Cache-Debug"); got != "1" {
		t.Errorf("caller mutation leaked into the prober: %q", got)
	}
}
