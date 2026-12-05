package verify

import (
	"net/http"
	"strings"
	"testing"

	"github.com/sitewarm/sitewarm/internal/cdn"
	"github.com/sitewarm/sitewarm/internal/probe"
)

// A server that does not take HEAD is reported per URL as a client error that
// is final: it is not retried and not turned into a GET.
func TestClassifyHeadNotSupported(t *testing.T) {
	hit := http.Header{"Cf-Cache-Status": {"HIT"}}
	for _, tc := range []struct {
		name   string
		method string
		status int
		want   cdn.State
		detail string
	}{
		{"head 405", probe.MethodHead, 405, cdn.ClientError, "HEAD not supported"},
		{"head 501", probe.MethodHead, 501, cdn.ClientError, "HEAD not supported"},
		{"get 405 stays a client error", probe.MethodGet, 405, cdn.ClientError, ""},
		{"get 501 stays an error", probe.MethodGet, 501, cdn.Error, ""},
		{"unset method 501 stays an error", "", 501, cdn.Error, ""},
		{"head 404 is plain", probe.MethodHead, 404, cdn.ClientError, ""},
		{"head 500 is plain", probe.MethodHead, 500, cdn.Error, ""},
		{"head 200 is classified", probe.MethodHead, 200, cdn.Hit, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := Classify(probe.Observation{Method: tc.method, Status: tc.status, Header: hit})
			if v.State != tc.want {
				t.Fatalf("state = %s, want %s", v.State, tc.want)
			}
			if tc.detail != "" && !strings.Contains(v.Detail, tc.detail) {
				t.Errorf("detail %q lacks %q", v.Detail, tc.detail)
			}
			if tc.detail == "" && strings.Contains(v.Detail, "HEAD not supported") {
				t.Errorf("unexpected HEAD detail %q", v.Detail)
			}
			if tc.detail != "" && Terminal(v.State) == false {
				t.Error("must be final, not retried")
			}
		})
	}
}
