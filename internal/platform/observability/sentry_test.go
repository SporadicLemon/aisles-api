package observability

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/SporadicLemon/aisles-api/internal/platform/config"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
)

// fakeTransport keeps events instead of sending them.
type fakeTransport struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (f *fakeTransport) Configure(sentry.ClientOptions)        {}
func (f *fakeTransport) Flush(time.Duration) bool              { return true }
func (f *fakeTransport) FlushWithContext(context.Context) bool { return true }
func (f *fakeTransport) Close()                                {}
func (f *fakeTransport) SendEvent(e *sentry.Event) {
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
}

func (f *fakeTransport) byType(typ string) (out []*sentry.Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// withSentry points the global hub at a fresh client with a fake transport for the test.
// The global hub is shared, so tests using it don't run in parallel.
func withSentry(t *testing.T) *fakeTransport {
	t.Helper()
	ft := &fakeTransport{}
	opts := Options(config.Config{
		SentryDSN: "https://key@o1.ingest.sentry.io/1", SentryEnvironment: "test", SentryTracesSampleRate: 1,
	}, "aisles-api@test")
	opts.Transport = ft
	client, err := sentry.NewClient(opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	hub := sentry.CurrentHub()
	previous := hub.Client()
	hub.BindClient(client)
	t.Cleanup(func() { hub.BindClient(previous) })
	return ft
}

func TestInitWithoutDSNIsNoop(t *testing.T) {
	flush, err := Init(config.Config{}, "x")
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	flush()
	if enabled() {
		t.Fatal("Sentry is on without a DSN")
	}
	if LogHandler(context.Background()) != nil {
		t.Fatal("LogHandler should be nil with Sentry off")
	}
	called := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	Middleware()(next).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if !called {
		t.Fatal("Middleware didn't pass the request through")
	}
}

func TestScrubRemovesQueryHeadersAndBody(t *testing.T) {
	ev := &sentry.Event{Request: &sentry.Request{
		URL:         "https://api.example/v1/stores/search?q=CB1+2AB",
		QueryString: "q=CB1+2AB",
		Data:        `{"postcode":"CB1 2AB"}`,
		Cookies:     "session=abc",
		Headers: map[string]string{
			"User-Agent": "Sortie/1.0", "X-Request-Id": "r1",
			"Authorization": "Bearer x", "X-Forwarded-For": "203.0.113.9", "Cookie": "session=abc",
		},
		Env: map[string]string{"REMOTE_ADDR": "203.0.113.9"},
	}}
	scrub(ev)

	r := ev.Request
	if r.URL != "https://api.example/v1/stores/search" {
		t.Errorf("URL = %q", r.URL)
	}
	if r.QueryString != "" || r.Data != "" || r.Cookies != "" || r.Env != nil {
		t.Errorf("request kept data: %+v", r)
	}
	if len(r.Headers) != 2 || r.Headers["User-Agent"] == "" || r.Headers["X-Request-Id"] == "" {
		t.Errorf("headers = %v", r.Headers)
	}
	all := r.URL + r.QueryString + r.Data + r.Cookies + strings.Join(mapValues(r.Headers), " ")
	if strings.Contains(all, "CB1") || strings.Contains(all, "203.0.113.9") {
		t.Errorf("personal data survived: %q", all)
	}
}

func mapValues(m map[string]string) (out []string) {
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestPanicIsCapturedAndStillJSON500(t *testing.T) {
	ft := withSentry(t)
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("boom") })
	h := middleware.Chain(mux, middleware.RequestID(), middleware.Recover(log), Middleware())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/boom?cell=gcpvj", nil))

	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "internal_error") {
		t.Fatalf("response = %d %s", rec.Code, rec.Body)
	}
	events := ft.byType("")
	if len(events) != 1 {
		t.Fatalf("got %d error events, want 1", len(events))
	}
	ev := events[0]
	if ev.Tags["request_id"] == "" {
		t.Error("event has no request_id tag")
	}
	if ev.Request == nil || strings.Contains(ev.Request.URL, "gcpvj") || ev.Request.QueryString != "" {
		t.Errorf("event request kept the query: %+v", ev.Request)
	}
	txs := ft.byType("transaction")
	if len(txs) != 1 || txs[0].Transaction != "GET /boom" {
		t.Fatalf("transactions = %v", txs)
	}
}

func TestCaptureErrorAndProbesUntraced(t *testing.T) {
	ft := withSentry(t)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /fail", func(w http.ResponseWriter, r *http.Request) {
		CaptureError(r.Context(), errors.New("database down"))
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	h := middleware.Chain(mux, Middleware())

	for _, path := range []string{"/fail", "/healthz"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	}

	events := ft.byType("")
	if len(events) != 1 || events[0].Exception[0].Value != "database down" {
		t.Fatalf("error events = %v", events)
	}
	txs := ft.byType("transaction")
	if len(txs) != 1 || txs[0].Transaction != "GET /fail" {
		t.Fatalf("want only the /fail transaction, got %d", len(txs))
	}
}

func TestWithCheckIn(t *testing.T) {
	ft := withSentry(t)

	jobErr := errors.New("overpass down")
	if err := WithCheckIn("store-import-test", "0 4 * * 0", func() error { return jobErr }); !errors.Is(err, jobErr) {
		t.Fatalf("err = %v", err)
	}
	checkIns := ft.byType("check_in")
	if len(checkIns) != 2 {
		t.Fatalf("got %d check-ins, want 2", len(checkIns))
	}
	first, last := checkIns[0].CheckIn, checkIns[1].CheckIn
	if first.Status != sentry.CheckInStatusInProgress || last.Status != sentry.CheckInStatusError || first.ID != last.ID {
		t.Fatalf("check-ins = %+v then %+v", first, last)
	}
	if checkIns[0].MonitorConfig == nil || checkIns[0].MonitorConfig.Timezone != "Europe/London" {
		t.Fatalf("monitor config = %+v", checkIns[0].MonitorConfig)
	}
}

func TestTidyExceptions(t *testing.T) {
	t.Parallel()

	ev := &sentry.Event{Exception: []sentry.Exception{{
		Type:  "*fmt.wrapError",
		Value: "database: down",
		Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{
			{Module: "net/http", Function: "HandlerFunc.ServeHTTP"},
			{Module: modulePrefix + "internal/stores", Function: "handler.fail"},
			{Module: thisPackage, Function: "CaptureError"},
		}},
	}}}
	tidyExceptions(ev)

	ex := ev.Exception[0]
	if ex.Type != "error" {
		t.Errorf("type = %q, want error", ex.Type)
	}
	frames := ex.Stacktrace.Frames
	if len(frames) != 2 || frames[1].Function != "handler.fail" {
		t.Fatalf("frames = %+v", frames)
	}
	if frames[0].InApp || !frames[1].InApp {
		t.Errorf("in-app = %v, %v; want false, true", frames[0].InApp, frames[1].InApp)
	}
}
