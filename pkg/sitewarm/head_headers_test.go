package sitewarm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sitewarm/sitewarm/internal/report"
	"github.com/sitewarm/sitewarm/pkg/sitewarm"
)

type wire struct {
	method string
	header http.Header
}

// edge answers like a CDN that debug-labels its cache status and, as most do,
// serves a HIT only to a GET that came before.
func edge(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, func() []wire) {
	t.Helper()
	var mu sync.Mutex
	var seen []wire
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, wire{r.Method, r.Header.Clone()})
		mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []wire {
		mu.Lock()
		defer mu.Unlock()
		return append([]wire(nil), seen...)
	}
}

func okHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cf-Cache-Status", "HIT")
	w.Header().Set("X-Debug-Cache", "edge=sjc; ttl=600")
	w.Header().Set("Content-Type", "text/html")
	w.Header().Add("Set-Cookie", "session=topsecretvalue; Path=/")
	w.Write([]byte("<html><head></head><body></body></html>"))
}

func TestScanDefaultsToGetAndReportsIt(t *testing.T) {
	srv, seen := edge(t, okHandler)
	res, err := sitewarm.Scan(context.Background(), fastOptions(writeCSV(t, srv.URL+"/")))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range seen() {
		if w.method != "GET" {
			t.Fatalf("default method = %s", w.method)
		}
	}
	if res.Settings.Method != "GET" {
		t.Errorf("settings.method = %q", res.Settings.Method)
	}
	for _, e := range res.Results {
		if e.Method != "GET" || !e.Warmed {
			t.Errorf("entry: method %q warmed %v", e.Method, e.Warmed)
		}
	}
	if strings.Contains(res.Summary.Verdict, "diagnostic") {
		t.Errorf("a GET run is not a diagnostic: %q", res.Summary.Verdict)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "diagnostic") {
			t.Errorf("a GET run carries the HEAD label: %q", w)
		}
	}
}

func TestScanHeadIsLabelledDiagnosticEverywhere(t *testing.T) {
	srv, seen := edge(t, okHandler)
	o := fastOptions(writeCSV(t, srv.URL+"/"))
	o.Method = "HEAD"
	res, err := sitewarm.Scan(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen()) == 0 {
		t.Fatal("no request")
	}
	for _, w := range seen() {
		if w.method != "HEAD" {
			t.Fatalf("server saw %s", w.method)
		}
	}
	if res.Settings.Method != "HEAD" {
		t.Errorf("settings.method = %q", res.Settings.Method)
	}
	if res.Warnings[0] != report.DiagnosticHead || !strings.Contains(res.Warnings[0], "HEAD requests do not warm caches") {
		t.Errorf("first warning = %q", res.Warnings[0])
	}
	v := res.Summary.Verdict
	if !strings.HasPrefix(v, "diagnostic: HEAD requests do not warm caches") || strings.Contains(v, "cache verified;") {
		t.Errorf("verdict claims more than a diagnostic: %q", v)
	}
	for _, e := range res.Results {
		if e.Method != "HEAD" {
			t.Errorf("entry method %q", e.Method)
		}
		// A hit seen over HEAD is not evidence that the URL was warmed.
		if e.Warmed {
			t.Errorf("%s: a HEAD run must not claim warmed", e.URL)
		}
	}
	var table bytes.Buffer
	if err := report.WriteTable(&table, res); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(table.String(), "diagnostic: HEAD requests do not warm caches\n") {
		t.Errorf("table does not lead with the label:\n%s", table.String())
	}
	var js bytes.Buffer
	if err := report.WriteJSON(&js, res); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(js.String(), `"method": "HEAD"`) || !strings.Contains(js.String(), "diagnostic: HEAD requests do not warm caches") {
		t.Errorf("receipt lacks the method or the label:\n%s", js.String())
	}
}

// HEAD answered with 405 or 501 is reported per URL, once, and never turned
// into a GET.
func TestScanHeadNotSupportedIsReportedPerURLWithoutFallback(t *testing.T) {
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		srv, seen := edge(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodHead && r.URL.Path == "/nohead" {
				w.WriteHeader(status)
				return
			}
			okHandler(w, r)
		})
		o := fastOptions(writeCSV(t, srv.URL+"/nohead", srv.URL+"/ok"))
		o.Method = "head"
		o.FailOn = sitewarm.StrictFailOn
		res, err := sitewarm.Scan(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		perURL := map[string]sitewarm.State{}
		for _, e := range res.Results {
			perURL[e.URL] = e.State
			if strings.HasSuffix(e.URL, "/nohead") && !strings.Contains(e.Detail, "HEAD not supported") {
				t.Errorf("status %d: detail %q", status, e.Detail)
			}
		}
		if perURL[srv.URL+"/nohead"] != sitewarm.ClientError || perURL[srv.URL+"/ok"] != sitewarm.Hit {
			t.Errorf("status %d: states %v", status, perURL)
		}
		if res.Summary.Passed {
			t.Errorf("status %d: a URL that refuses HEAD must fail the run with the strict --fail-on", status)
		}
		n := 0
		for _, w := range seen() {
			if w.method != "HEAD" {
				t.Errorf("status %d: fallback to %s", status, w.method)
			}
			if strings.Contains(w.header.Get("X-Test"), "never") {
				t.Error("unexpected header")
			}
			n++
		}
		// 2 profiles x (1 refused attempt + 1 hit) and no retries of the refusal.
		if n != 4 {
			t.Errorf("status %d: %d requests, want 4 (no retries, no fallback)", status, n)
		}
	}
}

func TestScanMethodAndHeaderValidation(t *testing.T) {
	long := strings.Repeat("a", 513)
	for _, tc := range []struct {
		name   string
		mutate func(o *sitewarm.Options)
	}{
		{"method post", func(o *sitewarm.Options) { o.Method = "post" }},
		{"host", func(o *sitewarm.Options) { o.Headers = []string{"Host: evil.example"} }},
		{"cookie", func(o *sitewarm.Options) { o.Headers = []string{"Cookie: a=b"} }},
		{"authorization", func(o *sitewarm.Options) { o.Headers = []string{"Authorization: Bearer x"} }},
		{"user-agent", func(o *sitewarm.Options) { o.Headers = []string{"User-Agent: Googlebot/2.1"} }},
		{"content-length", func(o *sitewarm.Options) { o.Headers = []string{"Content-Length: 5"} }},
		{"connection", func(o *sitewarm.Options) { o.Headers = []string{"Connection: close"} }},
		{"transfer-encoding", func(o *sitewarm.Options) { o.Headers = []string{"Transfer-Encoding: chunked"} }},
		{"proxy", func(o *sitewarm.Options) { o.Headers = []string{"Proxy-Authorization: x"} }},
		{"crawler value", func(o *sitewarm.Options) { o.Headers = []string{"X-Cache-Debug: Googlebot"} }},
		{"value too long", func(o *sitewarm.Options) { o.Headers = []string{"X-Cache-Debug: " + long} }},
		{"cache-poisoning header", func(o *sitewarm.Options) { o.Headers = []string{"X-Forwarded-Host: evil.example"} }},
		{"range", func(o *sitewarm.Options) { o.Headers = []string{"Range: bytes=0-1"} }},
		{"response location", func(o *sitewarm.Options) { o.ResponseHeaders = []string{"Location"} }},
		{"response set-cookie", func(o *sitewarm.Options) { o.ResponseHeaders = []string{"Set-Cookie"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, seen := edge(t, okHandler)
			o := fastOptions(writeCSV(t, srv.URL+"/"))
			tc.mutate(&o)
			_, err := sitewarm.Scan(context.Background(), o)
			if !errors.Is(err, sitewarm.ErrConfig) {
				t.Fatalf("err = %v, want ErrConfig", err)
			}
			if len(seen()) != 0 {
				t.Error("a request was sent despite the invalid configuration")
			}
		})
	}
}

func TestScanSendsHeadersButReportsOnlyTheirNames(t *testing.T) {
	const secretish = "value-that-must-not-leak-42"
	srv, seen := edge(t, okHandler)
	o := fastOptions(writeCSV(t, srv.URL+"/"))
	o.Headers = []string{"X-Cache-Debug: " + secretish, "Fastly-Debug: 1"}
	o.ResponseHeaders = []string{"x-debug-cache", "Cf-Cache-Status", "X-Absent"}
	res, err := sitewarm.Scan(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range seen() {
		if w.header.Get("X-Cache-Debug") != secretish || w.header.Get("Fastly-Debug") != "1" {
			t.Fatalf("headers not sent: %v", w.header)
		}
		if ua := w.header.Get("User-Agent"); !strings.Contains(ua, "sitewarm/") {
			t.Errorf("honest User-Agent lost: %q", ua)
		}
	}
	var js bytes.Buffer
	if err := report.WriteJSON(&js, res); err != nil {
		t.Fatal(err)
	}
	var table bytes.Buffer
	if err := report.WriteTable(&table, res); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"json": js.String(), "table": table.String()} {
		if strings.Contains(out, secretish) {
			t.Errorf("%s output contains a request header value", name)
		}
		if strings.Contains(out, "topsecretvalue") {
			t.Errorf("%s output contains a Set-Cookie value", name)
		}
	}
	var got struct {
		Settings struct {
			Method          string
			RequestHeaders  []string `json:"request_headers"`
			ResponseHeaders []string `json:"response_headers"`
		}
		Results []struct {
			ResponseHeaders map[string]string `json:"response_headers"`
		}
	}
	if err := json.Unmarshal(js.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Settings.RequestHeaders, ",") != "Fastly-Debug,X-Cache-Debug" {
		t.Errorf("request_headers = %v", got.Settings.RequestHeaders)
	}
	if strings.Join(got.Settings.ResponseHeaders, ",") != "X-Debug-Cache,Cf-Cache-Status,X-Absent" {
		t.Errorf("settings response_headers = %v", got.Settings.ResponseHeaders)
	}
	if len(got.Results) == 0 {
		t.Fatal("no results")
	}
	for _, r := range got.Results {
		if r.ResponseHeaders["X-Debug-Cache"] != "edge=sjc; ttl=600" || r.ResponseHeaders["Cf-Cache-Status"] != "HIT" {
			t.Errorf("recorded = %v", r.ResponseHeaders)
		}
		if _, ok := r.ResponseHeaders["X-Absent"]; ok {
			t.Error("absent header recorded")
		}
	}
}

func TestScanWithoutNewOptionsKeepsReportShape(t *testing.T) {
	srv, _ := edge(t, okHandler)
	res, err := sitewarm.Scan(context.Background(), fastOptions(writeCSV(t, srv.URL+"/")))
	if err != nil {
		t.Fatal(err)
	}
	var js bytes.Buffer
	if err := report.WriteJSON(&js, res); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"request_headers"`, `"response_headers"`} {
		if strings.Contains(js.String(), key) {
			t.Errorf("%s must be left out when not used", key)
		}
	}
}
