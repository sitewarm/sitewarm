package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestScanFlagsMethodAndHeaders(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	var debug []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		debug = append(debug, r.Header.Get("X-Cache-Debug"))
		mu.Unlock()
		w.Header().Set("Cf-Cache-Status", "HIT")
		w.Header().Set("X-Edge", "sjc")
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><head></head></html>"))
	}))
	defer srv.Close()

	h := newHarness()
	args := []string{"scan", "--top-from", csvFor(t, srv.URL+"/a"), "--rps", "0", "--max-wait", "0",
		"--method", "HEAD", "--header", "X-Cache-Debug: tok-123", "--header", "Fastly-Debug: 1",
		"--response-header", "X-Edge,Cf-Cache-Status", "--format", "json"}
	if code := run(context.Background(), args, h.env()); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	mu.Lock()
	for i, m := range methods {
		if m != "HEAD" || debug[i] != "tok-123" {
			t.Errorf("request %d: %s, debug %q", i, m, debug[i])
		}
	}
	mu.Unlock()
	if !strings.Contains(h.stderr.String(), "diagnostic: HEAD requests do not warm caches") {
		t.Errorf("no HEAD notice on stderr: %q", h.stderr.String())
	}
	out := h.stdout.String()
	if strings.Contains(out, "tok-123") {
		t.Error("a request header value reached the report")
	}
	var r struct {
		Settings struct {
			Method         string   `json:"method"`
			RequestHeaders []string `json:"request_headers"`
		}
		Warnings []string
		Summary  struct{ Verdict string }
		Results  []struct {
			Method          string
			Warmed          bool
			ResponseHeaders map[string]string `json:"response_headers"`
		}
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if r.Settings.Method != "HEAD" || strings.Join(r.Settings.RequestHeaders, ",") != "Fastly-Debug,X-Cache-Debug" {
		t.Errorf("settings = %+v", r.Settings)
	}
	if len(r.Warnings) == 0 || r.Warnings[0] != "diagnostic: HEAD requests do not warm caches" {
		t.Errorf("warnings = %v", r.Warnings)
	}
	if !strings.HasPrefix(r.Summary.Verdict, "diagnostic: HEAD requests do not warm caches") {
		t.Errorf("verdict = %q", r.Summary.Verdict)
	}
	if len(r.Results) != 2 {
		t.Fatalf("%d results", len(r.Results))
	}
	for _, e := range r.Results {
		if e.Method != "HEAD" || e.Warmed || e.ResponseHeaders["X-Edge"] != "sjc" || e.ResponseHeaders["Cf-Cache-Status"] != "HIT" {
			t.Errorf("entry = %+v", e)
		}
	}
}

func TestScanFlagsRefuseBadInput(t *testing.T) {
	const secretish = "tok-must-not-be-echoed"
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"method", []string{"--method", "post"}},
		{"host", []string{"--header", "Host: evil.example"}},
		{"cookie", []string{"--header", "Cookie: s=" + secretish}},
		{"authorization", []string{"--header", "Authorization: Bearer " + secretish}},
		{"user-agent", []string{"--header", "User-Agent: Googlebot/2.1 " + secretish}},
		{"no colon", []string{"--header", secretish}},
		{"set-cookie response", []string{"--response-header", "Set-Cookie"}},
		{"cache-poisoning header", []string{"--header", "X-Forwarded-Host: " + secretish}},
		{"x-client-ip", []string{"--header", "X-Client-IP: " + secretish}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
			defer srv.Close()
			h := newHarness()
			args := append([]string{"scan", "--top-from", csvFor(t, srv.URL+"/a"), "--rps", "0"}, tc.args...)
			if code := run(context.Background(), args, h.env()); code != exitUsage {
				t.Fatalf("exit %d, want %d; stderr: %s", code, exitUsage, h.stderr.String())
			}
			if strings.Contains(h.stderr.String(), secretish) || strings.Contains(h.stdout.String(), secretish) {
				t.Errorf("a header value was echoed: %q", h.stderr.String())
			}
			if hits.Load() != 0 {
				t.Error("a request was sent")
			}
		})
	}
}

func TestScanMethodDefaultsToGet(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		w.Header().Set("Cf-Cache-Status", "HIT")
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><head></head></html>"))
	}))
	defer srv.Close()
	h := newHarness()
	args := []string{"scan", "--top-from", csvFor(t, srv.URL+"/a"), "--rps", "0", "--max-wait", "0"}
	if code := run(context.Background(), args, h.env()); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	mu.Lock()
	defer mu.Unlock()
	for _, m := range methods {
		if m != "GET" {
			t.Errorf("default method %s", m)
		}
	}
	if strings.Contains(h.stderr.String(), "diagnostic") || strings.Contains(h.stdout.String(), "diagnostic") {
		t.Error("a GET run is labelled diagnostic")
	}
}
