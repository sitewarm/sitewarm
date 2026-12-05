package report

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/sitewarm/sitewarm/internal/cdn"
	"github.com/sitewarm/sitewarm/internal/probe"
	"github.com/sitewarm/sitewarm/internal/verify"
)

func hitOutcome(method string) verify.Outcome {
	obs := probe.Observation{Method: method, Status: 200, Header: http.Header{"Cf-Cache-Status": {"HIT"}, "X-Cache-Debug": {"edge"}}}
	return verify.Outcome{State: cdn.Hit, InitialState: cdn.Hit, Attempts: 1, Last: &obs, First: &obs,
		Verdict: verify.Verdict{State: cdn.Hit}}
}

func TestEntryMethodAndWarmed(t *testing.T) {
	for _, tc := range []struct {
		method string
		warmed bool
	}{
		{probe.MethodGet, true},
		{probe.MethodHead, false},
	} {
		e := entry(hitOutcome(tc.method))
		if e.Method != tc.method || e.Warmed != tc.warmed {
			t.Errorf("%s: method %q warmed %v", tc.method, e.Method, e.Warmed)
		}
	}
	if e := entry(SkippedOutcome(verify.Pair{})); e.Method != "" {
		t.Errorf("a URL never requested has no method, got %q", e.Method)
	}
}

func TestBuildVerdictByMethod(t *testing.T) {
	failOn, _ := ParseFailOn(DefaultFailOn)
	for _, tc := range []struct {
		name     string
		method   string
		outcomes []verify.Outcome
		prefix   string
		contains string
		excludes string
	}{
		{"get pass", probe.MethodGet, []verify.Outcome{hitOutcome("GET")}, "cache verified", "", "diagnostic"},
		{"head pass", probe.MethodHead, []verify.Outcome{hitOutcome("HEAD")}, "diagnostic: HEAD requests do not warm caches", "not a warm verification", "cache verified;"},
		{"head none verified", probe.MethodHead, []verify.Outcome{SkippedOutcome(verify.Pair{})}, "diagnostic: HEAD requests do not warm caches", "skipped-robots", ""},
		{"head empty", probe.MethodHead, nil, "diagnostic: HEAD requests do not warm caches", "no URL was verified", ""},
		{"head failed", probe.MethodHead, []verify.Outcome{{State: cdn.ClientError, Last: &probe.Observation{Method: "HEAD", Status: 405}}}, "diagnostic: HEAD requests do not warm caches", "failed: 1 of 1", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Report{Settings: Settings{Method: tc.method}}
			Build(r, tc.outcomes, failOn)
			v := r.Summary.Verdict
			if !strings.HasPrefix(v, tc.prefix) || !strings.Contains(v, tc.contains) {
				t.Errorf("verdict %q", v)
			}
			if tc.excludes != "" && strings.Contains(v, tc.excludes) {
				t.Errorf("verdict %q contains %q", v, tc.excludes)
			}
			labelled := len(r.Warnings) > 0 && r.Warnings[0] == DiagnosticHead
			if labelled != (tc.method == probe.MethodHead) {
				t.Errorf("warnings = %v", r.Warnings)
			}
		})
	}
}

func TestBuildRecordsOnlyRequestedResponseHeaders(t *testing.T) {
	failOn, _ := ParseFailOn(DefaultFailOn)
	r := &Report{Settings: Settings{Method: "GET", ResponseHeaders: []string{"X-Cache-Debug", "X-Missing"}}}
	Build(r, []verify.Outcome{hitOutcome("GET")}, failOn)
	got := r.Results[0].ResponseHeaders
	if len(got) != 1 || got["X-Cache-Debug"] != "edge" {
		t.Errorf("recorded %v", got)
	}
	r = &Report{Settings: Settings{Method: "GET"}}
	Build(r, []verify.Outcome{hitOutcome("GET")}, failOn)
	if r.Results[0].ResponseHeaders != nil {
		t.Errorf("nothing was asked for, got %v", r.Results[0].ResponseHeaders)
	}
}

func TestWriteCSVMethodColumnOnlyForHead(t *testing.T) {
	failOn, _ := ParseFailOn(DefaultFailOn)
	for method, wantHeader := range map[string]string{
		"GET":  "url,status,state",
		"HEAD": "url,status,state,method",
	} {
		r := &Report{Settings: Settings{Method: method}}
		Build(r, []verify.Outcome{hitOutcome(method)}, failOn)
		var b bytes.Buffer
		if err := WriteCSV(&b, r); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(b.String()), "\n")
		if lines[0] != wantHeader {
			t.Errorf("%s: header %q, want %q", method, lines[0], wantHeader)
		}
		if method == "HEAD" && !strings.HasSuffix(lines[1], ",HEAD") {
			t.Errorf("row %q lacks the method", lines[1])
		}
		if method == "GET" && strings.Count(lines[1], ",") != 2 {
			t.Errorf("GET row changed shape: %q", lines[1])
		}
	}
}

func TestWriteTableHeadLabel(t *testing.T) {
	failOn, _ := ParseFailOn(DefaultFailOn)
	for method, want := range map[string]bool{"GET": false, "HEAD": true} {
		r := &Report{Settings: Settings{Method: method}}
		Build(r, []verify.Outcome{hitOutcome(method)}, failOn)
		var b bytes.Buffer
		if err := WriteTable(&b, r); err != nil {
			t.Fatal(err)
		}
		if got := strings.HasPrefix(b.String(), DiagnosticHead+"\n"); got != want {
			t.Errorf("%s: label first = %v\n%s", method, got, b.String())
		}
	}
}
