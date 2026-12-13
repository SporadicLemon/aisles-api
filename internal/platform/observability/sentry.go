// Package observability sends errors, traces, warning and error logs, and cron check-ins
// to Sentry. Everything here is a no-op until Init is called with a DSN, so tests, CI and
// local runs without SENTRY_DSN send nothing.
package observability

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	sentryslog "github.com/getsentry/sentry-go/slog"

	"github.com/SporadicLemon/aisles-api/internal/platform/config"
	"github.com/SporadicLemon/aisles-api/internal/platform/middleware"
)

const flushTimeout = 2 * time.Second

// keptHeaders are the only request headers sent to Sentry. Everything else (cookies,
// authorisation, forwarded addresses) is dropped.
var keptHeaders = map[string]bool{"User-Agent": true, "X-Request-Id": true}

// untracedPaths are probes: tracing them would only spend quota.
var untracedPaths = map[string]bool{"/healthz": true, "/readyz": true}

// enabled reports whether a client with a DSN is bound. The SDK binds a DSN-less client
// to the global hub by default, so checking for a client alone isn't enough.
func enabled() bool {
	c := sentry.CurrentHub().Client()
	return c != nil && c.Options().Dsn != ""
}

// Init starts the SDK when cfg.SentryDSN is set. The returned flush sends anything
// buffered; call it before the process exits. With no DSN, Init does nothing.
func Init(cfg config.Config, release string) (flush func(), err error) {
	if cfg.SentryDSN == "" {
		return func() {}, nil
	}
	if err := sentry.Init(Options(cfg, release)); err != nil {
		return func() {}, fmt.Errorf("sentry: %w", err)
	}
	return func() { sentry.Flush(flushTimeout) }, nil
}

// Options are the client options Init uses. Tests use them with a fake transport.
func Options(cfg config.Config, release string) sentry.ClientOptions {
	return sentry.ClientOptions{
		Dsn:              cfg.SentryDSN,
		Environment:      cfg.SentryEnvironment,
		Release:          release,
		SendDefaultPII:   false,
		AttachStacktrace: true,
		EnableTracing:    true,
		TracesSampleRate: cfg.SentryTracesSampleRate,
		BeforeSend: func(event *sentry.Event, hint *sentry.EventHint) *sentry.Event {
			if hint != nil && hint.RecoveredException == http.ErrAbortHandler { //nolint:errorlint // net/http compares this sentinel the same way
				return nil
			}
			scrub(event)
			tidyExceptions(event)
			return event
		},
		BeforeSendTransaction: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			if event.Request != nil {
				if u, err := url.Parse(event.Request.URL); err == nil && untracedPaths[u.Path] {
					return nil
				}
			}
			scrub(event)
			return event
		},
	}
}

// scrub keeps request data to the method, the path and two harmless headers. Store
// lookups carry a location in the query string, so no query string is ever sent.
func scrub(event *sentry.Event) {
	req := event.Request
	if req == nil {
		return
	}
	req.QueryString = ""
	req.Data = ""
	req.Cookies = ""
	req.Env = nil
	if u, err := url.Parse(req.URL); err == nil {
		u.RawQuery, u.Fragment, u.User = "", "", nil
		req.URL = u.String()
	} else {
		req.URL = ""
	}
	for k := range req.Headers {
		if !keptHeaders[http.CanonicalHeaderKey(k)] {
			delete(req.Headers, k)
		}
	}
}

// modulePrefix marks this service's own frames. Builds use -trimpath, which hides where
// the standard library lives, so the SDK would otherwise call every frame "in app".
const modulePrefix = "github.com/SporadicLemon/aisles-api/"

const thisPackage = modulePrefix + "internal/platform/observability"

// plainErrorTypes say nothing about the failure, only how the error was built.
var plainErrorTypes = map[string]bool{
	"*errors.errorString": true, "*fmt.wrapError": true, "*fmt.wrapErrors": true, "*errors.joinError": true,
}

// tidyExceptions makes issues readable: only this module's frames are in app, the
// CaptureError frames that report the error are dropped (so the culprit is the caller),
// and plain error types become "error" so titles lead with the message.
func tidyExceptions(event *sentry.Event) {
	for i := range event.Exception {
		ex := &event.Exception[i]
		if plainErrorTypes[ex.Type] {
			ex.Type = "error"
		}
		if ex.Stacktrace == nil {
			continue
		}
		frames := ex.Stacktrace.Frames
		for len(frames) > 1 && frames[len(frames)-1].Module == thisPackage {
			frames = frames[:len(frames)-1]
		}
		for j := range frames {
			frames[j].InApp = strings.HasPrefix(frames[j].Module, modulePrefix)
		}
		ex.Stacktrace.Frames = frames
	}
}

// Middleware records each request as a transaction and reports panics, then re-panics so
// middleware.Recover still writes the JSON 500. It tags events with the request id.
// With Sentry off it passes requests straight through.
func Middleware() middleware.Middleware {
	if !enabled() {
		return func(next http.Handler) http.Handler { return next }
	}
	sh := sentryhttp.New(sentryhttp.Options{Repanic: true})
	return func(next http.Handler) http.Handler {
		tagged := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hub := sentry.GetHubFromContext(r.Context()); hub != nil {
				if id := middleware.RequestIDFrom(r.Context()); id != "" {
					hub.Scope().SetTag("request_id", id)
				}
			}
			next.ServeHTTP(w, r)
		})
		return sh.Handle(tagged)
	}
}

// CaptureError reports err as a Sentry issue on the request's hub, falling back to the
// global one. Call it wherever the API answers 500; a log line alone isn't an issue.
func CaptureError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	hub := sentry.GetHubFromContext(ctx)
	if hub == nil {
		hub = sentry.CurrentHub()
	}
	hub.CaptureException(err)
}

// LogHandler sends Warn and Error records to Sentry Logs, or returns nil when Sentry is
// off. Join it to the stdout handler with slog.NewMultiHandler.
func LogHandler(ctx context.Context) slog.Handler {
	if !enabled() {
		return nil
	}
	return sentryslog.Option{LogLevel: []slog.Level{slog.LevelWarn, slog.LevelError}}.NewSentryHandler(ctx)
}

// WithLogs returns base joined with the Sentry log handler, or base alone when Sentry is off.
func WithLogs(ctx context.Context, base slog.Handler) slog.Handler {
	if h := LogHandler(ctx); h != nil {
		return slog.NewMultiHandler(base, h)
	}
	return base
}

// MonitorConfig describes a scheduled job to Sentry Crons: schedule is a crontab
// in Europe/London. Sentry creates or updates the monitor from it on each check-in.
func MonitorConfig(schedule string) *sentry.MonitorConfig {
	return &sentry.MonitorConfig{
		Schedule:      sentry.CrontabSchedule(schedule),
		CheckInMargin: 60,
		MaxRuntime:    30,
		Timezone:      "Europe/London",
	}
}

// WithCheckIn runs job between an in_progress and an ok or error check-in for monitor
// slug. With Sentry off, or no schedule, it just runs job.
func WithCheckIn(slug, schedule string, job func() error) error {
	if !enabled() || schedule == "" {
		return job()
	}
	cfg := MonitorConfig(schedule)
	start := time.Now()
	id := sentry.CaptureCheckIn(&sentry.CheckIn{MonitorSlug: slug, Status: sentry.CheckInStatusInProgress}, cfg)
	err := job()
	status := sentry.CheckInStatusOK
	if err != nil {
		status = sentry.CheckInStatusError
	}
	done := &sentry.CheckIn{MonitorSlug: slug, Status: status, Duration: time.Since(start)}
	if id != nil {
		done.ID = *id
	}
	sentry.CaptureCheckIn(done, cfg)
	return err
}
