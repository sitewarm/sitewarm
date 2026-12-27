// Package report builds the scan report and decides which results fail.
package report

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/sitewarm/sitewarm/internal/cdn"
	"github.com/sitewarm/sitewarm/internal/probe"
	"github.com/sitewarm/sitewarm/internal/verify"
)

// Tokens accepted by --fail-on besides the cache states.
const (
	NoIndex      = "noindex"
	Inconclusive = string(probe.IndexabilityInconclusive)
)

// DefaultFailOn is the documented --fail-on default: only real breakage turns
// a run red, a 5xx or unreachable page (error), a page that is noindex or answers 4xx
// (client-error), or a run that did not finish (incomplete).
// Cache problems (miss, bypass, stale) and redirect errors are reported as
// warnings.
const DefaultFailOn = "error,incomplete,noindex,client-error"

// StrictFailOn is the --fail-on default of sitewarm 1.0 and earlier. Pass it
// to --fail-on to restore that behavior.
const StrictFailOn = "miss,client-error,error,incomplete,noindex,redirect-error"

// warnStates are the states reported as warnings when they do not fail the
// run: the cache problems, and redirect-error, where no cache state was
// observed at all. They never change the exit code, and a run that has one
// never says the cache was verified.
var warnStates = map[cdn.State]bool{cdn.Miss: true, cdn.Bypass: true, cdn.Stale: true, cdn.RedirectError: true}

// FailOn is the set of states (plus noindex tokens) that fail a run.
type FailOn map[string]bool

// ParseFailOn parses a comma-separated --fail-on value. An empty value
// fails on nothing.
func ParseFailOn(s string) (FailOn, error) {
	valid := map[string]bool{NoIndex: true, Inconclusive: true}
	for _, st := range cdn.States {
		if st != cdn.Hit {
			valid[string(st)] = true
		}
	}
	f := FailOn{}
	for _, tok := range strings.Split(s, ",") {
		tok = strings.ToLower(strings.TrimSpace(tok))
		if tok == "" {
			continue
		}
		if !valid[tok] {
			return nil, fmt.Errorf("--fail-on: unknown value %q (valid: %s)", tok, strings.Join(validList(), ", "))
		}
		f[tok] = true
	}
	return f, nil
}

func validList() []string {
	var out []string
	for _, st := range cdn.States {
		if st != cdn.Hit {
			out = append(out, string(st))
		}
	}
	return append(out, NoIndex, Inconclusive)
}

// List returns the tokens in a stable order.
func (f FailOn) List() []string {
	var out []string
	for _, tok := range validList() {
		if f[tok] {
			out = append(out, tok)
		}
	}
	return out
}

// Fails reports whether a result fails the run. indexability-error fails
// with noindex: an unreadable body cannot prove the page is indexable.
func (f FailOn) Fails(state cdn.State, idx probe.Indexability) bool {
	switch {
	case f[string(state)]:
		return true
	case f[NoIndex] && (idx == probe.NoIndex || idx == probe.IndexabilityError):
		return true
	case f[Inconclusive] && idx == probe.IndexabilityInconclusive:
		return true
	}
	return false
}

// Entry is the report line for one URL and profile.
type Entry struct {
	URL     string `json:"url"`
	Profile string `json:"profile"`
	// LastMod is the <lastmod> of the URL in the sitemap, as written. It is
	// informational: it never affects a state or the verdict.
	LastMod      string      `json:"lastmod,omitempty"`
	FinalURL     string      `json:"final_url,omitempty"`
	Redirects    []probe.Hop `json:"redirects,omitempty"`
	InitialState cdn.State   `json:"initial_state,omitempty"`
	State        cdn.State   `json:"state"`
	Failed       bool        `json:"failed"`
	// Warned is true for a cache problem (miss, bypass, stale) or a redirect
	// error that did not fail the run because its state is not in --fail-on.
	Warned       bool            `json:"warned,omitempty"`
	Attempts     int             `json:"attempts"`
	HTTPStatus   int             `json:"http_status,omitempty"`
	CDN          string          `json:"cdn,omitempty"`
	CacheStatus  string          `json:"cache_status_raw,omitempty"`
	POP          string          `json:"pop,omitempty"`
	OtherCDNs    []cdn.Detection `json:"other_cdns,omitempty"`
	TTFBFirstMS  *int64          `json:"ttfb_first_ms"`
	TTFBFinalMS  *int64          `json:"ttfb_final_ms"`
	TimeToHitMS  *int64          `json:"time_to_hit_ms"`
	CacheControl string          `json:"cache_control,omitempty"`
	Age          string          `json:"age,omitempty"`
	Vary         string          `json:"vary,omitempty"`
	// SetCookie records only whether the header was present; its value is
	// never reported.
	SetCookie bool `json:"set_cookie"`
	// SetCookieNames lists the names of the cookies set, never their values or
	// attributes: see cookieNames for the limits.
	SetCookieNames     []string           `json:"set_cookie_names,omitempty"`
	Indexability       probe.Indexability `json:"indexability,omitempty"`
	IndexabilityDetail string             `json:"indexability_detail,omitempty"`
	// Canonical is the absolute canonical URL of the final page, from
	// <link rel="canonical"> in <head>. It is left out when the page has none.
	Canonical string `json:"canonical,omitempty"`
	// Warmed is true when the reported measurement came after the URL had
	// already been requested once in this run, or the first response was
	// already a HIT. It is false for a single request that was not a HIT.
	Warmed bool `json:"warmed"`
	// Method is the request method of the reported measurement: GET or HEAD.
	// It is left out for a URL that was never requested.
	Method string `json:"method,omitempty"`
	// ResponseHeaders holds the values of the response headers the run was
	// asked to record (--response-header), when present, cut to 256 bytes.
	ResponseHeaders map[string]string `json:"response_headers,omitempty"`
	Detail          string            `json:"detail,omitempty"`
	Warnings        []string          `json:"warnings,omitempty"`
}

// Summary aggregates the entries.
type Summary struct {
	Total    int               `json:"total"`
	ByState  map[cdn.State]int `json:"by_state"`
	HitRatio float64           `json:"hit_ratio"`
	Failed   int               `json:"failed"`
	// Warned counts the results with a cache problem (miss, bypass, stale)
	// or a redirect error that is not in --fail-on. It is left out when zero.
	Warned  int    `json:"warned,omitempty"`
	Passed  bool   `json:"passed"`
	Verdict string `json:"verdict"`
}

// Settings echoes the options the run used.
type Settings struct {
	Source        string   `json:"source"`
	Top           int      `json:"top"`
	Profiles      []string `json:"profiles"`
	Concurrency   int      `json:"concurrency"`
	RPS           float64  `json:"rps"`
	RetryInterval string   `json:"retry_interval"`
	MaxWait       string   `json:"max_wait"`
	RunTimeout    string   `json:"run_timeout"`
	FailOn        []string `json:"fail_on"`
	// IgnoreRobots is set when --from-sitemap ran without robots.txt.
	IgnoreRobots bool `json:"ignore_robots,omitempty"`
	// Method is the request method of the run: GET or HEAD. A HEAD run is a
	// diagnostic: it does not warm caches.
	Method string `json:"method,omitempty"`
	// RequestHeaders lists the names, never the values, of the extra request
	// headers the run sent.
	RequestHeaders []string `json:"request_headers,omitempty"`
	// ResponseHeaders lists the response headers recorded per result.
	ResponseHeaders []string `json:"response_headers,omitempty"`
}

// DiagnosticHead is printed on every HEAD run.
const DiagnosticHead = "diagnostic: HEAD requests do not warm caches"

// Report is the scan result.
type Report struct {
	Tool       string    `json:"tool"`
	Version    string    `json:"version"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	DurationMS int64     `json:"duration_ms"`
	// Stopped is set when the run ended early: run-timeout, SIGINT, SIGTERM
	// or canceled. Unfinished results are incomplete.
	Stopped  string   `json:"stopped,omitempty"`
	Settings Settings `json:"settings"`
	Summary  Summary  `json:"summary"`
	Warnings []string `json:"warnings"`
	Results  []Entry  `json:"results"`
}

// Standing limitations, printed on every report.
const (
	WarnSinglePoP = "verified only at the CDN PoP serving this machine; other PoPs were not checked"
	WarnVariants  = "a cache key that depends on device or User-Agent without saying so in Vary can make a hit unrepresentative of real users"
	verdictPass   = "cache verified; deploy freshness not verified"
)

// Build assembles the report from the scheduler outcomes. Warnings already
// in r (from the URL source) are kept after the standing ones.
func Build(r *Report, outcomes []verify.Outcome, failOn FailOn) {
	r.Tool = "sitewarm"
	r.Settings.FailOn = failOn.List()
	r.DurationMS = r.FinishedAt.Sub(r.StartedAt).Milliseconds()
	head := r.Settings.Method == probe.MethodHead
	standing := []string{WarnSinglePoP, WarnVariants}
	if head {
		standing = append([]string{DiagnosticHead}, standing...)
	}
	r.Warnings = append(standing, r.Warnings...)
	s := Summary{ByState: map[cdn.State]int{}}
	warnCounts := map[cdn.State]int{}
	r.Results = make([]Entry, 0, len(outcomes))
	for _, o := range outcomes {
		e := entry(o)
		if o.Last != nil {
			e.ResponseHeaders = probe.CaptureHeaders(o.Last.Header, r.Settings.ResponseHeaders)
		}
		e.Failed = failOn.Fails(e.State, e.Indexability)
		s.Total++
		s.ByState[e.State]++
		if e.Failed {
			s.Failed++
		} else if warnStates[e.State] {
			e.Warned = true
			s.Warned++
			warnCounts[e.State]++
		}
		r.Results = append(r.Results, e)
	}
	if s.Total > 0 {
		s.HitRatio = float64(s.ByState[cdn.Hit]) / float64(s.Total)
	}
	// A run where nothing was verified never passes, even when
	// skipped-robots is not in --fail-on. That includes an empty run, such
	// as one stopped while the sitemap was being read.
	noneVerified := s.ByState[cdn.SkippedRobots] == s.Total
	s.Passed = s.Failed == 0 && !noneVerified
	s.Verdict = verdict(s, noneVerified)
	if s.Warned > 0 {
		var parts []string
		for _, st := range cdn.States {
			if n := warnCounts[st]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s=%d", st, n))
			}
		}
		detail := strings.Join(parts, " ")
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d results are not served from cache (%s): a warning, not a failure, because those states are not in --fail-on; add them to --fail-on (or use %q) to fail on them", s.Warned, detail, StrictFailOn))
		if s.Passed {
			s.Verdict = fmt.Sprintf("passed with warnings: %d of %d results are not served from cache (%s); cache not verified for them; deploy freshness not verified", s.Warned, s.Total, detail)
		}
	}
	if head {
		s.Verdict = headVerdict(s.Verdict)
	}
	r.Summary = s
}

// verdict is the one-line summary of a run.
func verdict(s Summary, noneVerified bool) string {
	switch {
	case s.Failed > 0:
		return fmt.Sprintf("failed: %d of %d results are in --fail-on", s.Failed, s.Total)
	case s.Total == 0:
		return "failed: no URL was verified"
	case noneVerified:
		return fmt.Sprintf("failed: no URL was verified; all %d results are skipped-robots", s.Total)
	case s.ByState[cdn.Unknown] == s.Total-s.ByState[cdn.SkippedRobots]:
		// Every requested result was unrecognized or absent (for example a
		// site with no CDN): unknown stays unknown, and no cache was
		// verified. Skipped-robots results were never requested, so they
		// do not count. The run still passes: unknown is not in the
		// default --fail-on.
		return fmt.Sprintf("no cache state observed: all %d requested results are unknown; deploy freshness not verified", s.ByState[cdn.Unknown])
	default:
		return verdictPass
	}
}

// headVerdict relabels the verdict of a HEAD run: the cache states are what
// the CDN reported for HEAD, which does not warm it, so a pass never says the
// cache was verified.
func headVerdict(v string) string {
	if v == verdictPass {
		return DiagnosticHead + "; cache states are as reported for HEAD, not a warm verification; deploy freshness not verified"
	}
	return DiagnosticHead + "; " + v
}

// SkippedOutcome is the outcome of a pair that robots.txt kept from being
// requested.
func SkippedOutcome(p verify.Pair) verify.Outcome {
	return verify.Outcome{
		Pair: p, InitialState: cdn.SkippedRobots, State: cdn.SkippedRobots,
		Verdict: verify.Verdict{Detail: "not requested: robots.txt disallows it or could not be read"},
	}
}

func ms(d time.Duration) *int64 {
	v := d.Milliseconds()
	return &v
}

func entry(o verify.Outcome) Entry {
	e := Entry{
		URL:          o.URL,
		Profile:      o.Profile.Name,
		InitialState: o.InitialState,
		State:        o.State,
		Attempts:     o.Attempts,
		Detail:       o.Verdict.Detail,
	}
	if o.First != nil && o.First.HasTTFB {
		e.TTFBFirstMS = ms(o.First.TTFB)
	}
	if o.GotHit {
		e.TimeToHitMS = ms(o.TimeToHit)
	}
	e.Warmed = o.Attempts > 1 || o.InitialState == cdn.Hit
	last := o.Last
	if last == nil {
		return e
	}
	e.Method = last.Method
	if last.Method == probe.MethodHead {
		// HEAD never warms a cache: a hit seen with HEAD does not mean the
		// URL was warmed.
		e.Warmed = false
	}
	if last.HasTTFB {
		e.TTFBFinalMS = ms(last.TTFB)
	}
	e.FinalURL = last.FinalURL
	e.Redirects = last.Redirects
	e.HTTPStatus = last.Status
	e.CDN = o.Verdict.CDN.CDN
	e.CacheStatus = o.Verdict.CDN.Raw
	e.POP = o.Verdict.CDN.POP
	e.OtherCDNs = o.Verdict.CDN.Others
	if h := last.Header; h != nil {
		e.CacheControl = strings.Join(h.Values("Cache-Control"), ", ")
		e.Age = h.Get("Age")
		e.Vary = strings.Join(h.Values("Vary"), ", ")
		e.SetCookie = len(h.Values("Set-Cookie")) > 0
		e.SetCookieNames = cookieNames(h.Values("Set-Cookie"))
	}
	e.Indexability = last.Indexability
	e.IndexabilityDetail = last.IndexabilityDetail
	e.Canonical = last.Canonical
	if len(last.Redirects) > 0 && last.RedirectError == "" {
		e.Warnings = append(e.Warnings, fmt.Sprintf("redirected: %s → %s", last.URL, last.FinalURL))
	}
	if e.Indexability == probe.IndexabilityInconclusive {
		e.Warnings = append(e.Warnings, "indexability inconclusive: "+e.IndexabilityDetail)
	}
	return e
}

const (
	maxCookieNames   = 10
	maxCookieNameLen = 64
)

// cookieNames returns the names of the cookies in Set-Cookie header values, in
// header order: the text before the first "=", trimmed of spaces and tabs.
// Only the name is read; the value and the attributes are never kept. A header
// without "=", or whose name is empty or not an RFC 6265 token, adds no name.
// A name over maxCookieNameLen bytes is dropped, not truncated. Names are
// de-duplicated (case-sensitive, first kept) and capped at maxCookieNames.
func cookieNames(values []string) []string {
	var names []string
	for _, v := range values {
		name, _, ok := strings.Cut(v, "=")
		if !ok {
			continue
		}
		name = strings.Trim(name, " \t")
		if name == "" || len(name) > maxCookieNameLen || !isToken(name) || slices.Contains(names, name) {
			continue
		}
		names = append(names, name)
		if len(names) == maxCookieNames {
			break
		}
	}
	return names
}

// isToken reports whether s is an RFC 6265 token: visible ASCII without the
// separators ()<>@,;:\"/[]?={}.
func isToken(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= 0x20 || c >= 0x7f || strings.IndexByte(`()<>@,;:\"/[]?={}`, c) >= 0 {
			return false
		}
	}
	return true
}

// WriteJSON writes the report as indented JSON.
func WriteJSON(w io.Writer, r *Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}

// WriteCSV writes one row per result with the columns url,status,state.
// status is the HTTP status code, empty when there was no response. A HEAD
// run adds a fourth column, method, whose value is HEAD on every row, so the
// diagnostic nature of the run travels with the data; GET runs keep the three
// columns.
func WriteCSV(w io.Writer, r *Report) error {
	cw := csv.NewWriter(w)
	head := r.Settings.Method == probe.MethodHead
	header := []string{"url", "status", "state"}
	if head {
		header = append(header, "method")
	}
	cw.Write(header)
	for _, e := range r.Results {
		status := ""
		if e.HTTPStatus != 0 {
			status = strconv.Itoa(e.HTTPStatus)
		}
		row := []string{e.URL, status, string(e.State)}
		if head {
			row = append(row, probe.MethodHead)
		}
		cw.Write(row)
	}
	cw.Flush()
	return cw.Error()
}

// attention lists the states that do not fail by default but are
// highlighted because they will never become a hit.
var attention = map[cdn.State]bool{
	cdn.Bypass: true, cdn.Unknown: true, cdn.VariantUnverifiable: true,
	cdn.Challenged: true, cdn.Stale: true,
}

// WriteTable writes a human-readable summary. Failed rows are marked ✗ and
// highlighted states !.
func WriteTable(w io.Writer, r *Report) error {
	if r.Settings.Method == probe.MethodHead {
		fmt.Fprintln(w, DiagnosticHead)
		fmt.Fprintln(w)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STATE\tPROFILE\tURL\tCDN\tPOP\tTTFB 1st→last\tTO HIT\tINDEX\t")
	for _, e := range r.Results {
		mark := ""
		switch {
		case e.Failed:
			mark = " ✗"
		case e.Warned, attention[e.State]:
			mark = " !"
		}
		fmt.Fprintf(tw, "%s%s\t%s\t%s\t%s\t%s\t%s→%s\t%s\t%s\t\n",
			e.State, mark, e.Profile, e.URL, dash(e.CDN), dash(e.POP),
			msText(e.TTFBFirstMS), msText(e.TTFBFinalMS), msText(e.TimeToHitMS), dash(string(e.Indexability)))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	var counts []string
	for _, st := range cdn.States {
		if n := r.Summary.ByState[st]; n > 0 {
			counts = append(counts, fmt.Sprintf("%s=%d", st, n))
		}
	}
	fmt.Fprintf(w, "%d results: %s (hit ratio %.0f%%)\n", r.Summary.Total, strings.Join(counts, " "), r.Summary.HitRatio*100)
	var notable []string
	for _, st := range cdn.States {
		if n := r.Summary.ByState[st]; n > 0 && attention[st] {
			notable = append(notable, fmt.Sprintf("%s=%d", st, n))
		}
	}
	if len(notable) > 0 {
		fmt.Fprintf(w, "attention (warnings, not failing unless in --fail-on): %s\n", strings.Join(notable, " "))
	}
	var stale []string
	for _, e := range r.Results {
		if e.State == cdn.Stale {
			stale = append(stale, e.URL+" ("+e.Profile+")")
		}
	}
	if len(stale) > 0 {
		fmt.Fprintf(w, "stale after --max-wait: %s\n", strings.Join(stale, ", "))
	}
	if r.Stopped != "" {
		fmt.Fprintf(w, "stopped early: %s\n", r.Stopped)
	}
	for _, warn := range r.Warnings {
		fmt.Fprintf(w, "note: %s\n", warn)
	}
	_, err := fmt.Fprintln(w, r.Summary.Verdict)
	return err
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func msText(v *int64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%dms", *v)
}
