package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// clientErrorLogMessage is the stable message of a WebApp crash line: searches
// and alerts rely on it (docs/DEPLOY.md).
const clientErrorLogMessage = "web client error"

const (
	// clientErrorsPath is the operation path below apiBaseURL.
	clientErrorsPath = "/client-errors"
	// clientErrorMaxBody bounds one report.
	clientErrorMaxBody = 64 << 10

	// Lengths in characters, the same as in api/openapi.yaml.
	clientErrorMaxMessage        = 1000
	clientErrorMaxStack          = 8000
	clientErrorMaxComponentStack = 4000
	clientErrorMaxPath           = 500
	clientErrorMaxShort          = 200
	clientErrorMaxUserAgent      = 400

	// A user may send a burst of reports, then one per refill.
	clientErrorBurst  = 10
	clientErrorRefill = time.Minute
)

// limitClientErrorBody caps the body of a report before the generated server
// decodes it, and keeps the User-Agent header, which the strict handler does
// not see.
func limitClientErrorBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == clientErrorsPath {
			r.Body = http.MaxBytesReader(w, r.Body, clientErrorMaxBody)
			r = r.WithContext(context.WithValue(r.Context(), userAgentContextKey{}, r.UserAgent()))
		}
		next.ServeHTTP(w, r)
	})
}

// userLimiter is an in-memory token bucket per user. Its zero value is ready.
// The keys are signed-in users, so the map stays as small as the user table.
type userLimiter struct {
	mu      sync.Mutex
	buckets map[string]userBucket
}

type userBucket struct {
	tokens float64
	last   time.Time
}

func (l *userLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = userBucket{tokens: clientErrorBurst, last: now}
	}
	b.tokens = min(clientErrorBurst, b.tokens+now.Sub(b.last).Seconds()/clientErrorRefill.Seconds())
	b.last = now
	allowed := b.tokens >= 1
	if allowed {
		b.tokens--
	}
	if l.buckets == nil {
		l.buckets = make(map[string]userBucket)
	}
	l.buckets[key] = b
	return allowed
}

type userAgentContextKey struct{}

// ReportClientError implements POST /api/v1/client-errors: it writes the report
// to the server log and keeps nothing else.
func (h *handlers) ReportClientError(ctx context.Context, request gen.ReportClientErrorRequestObject) (gen.ReportClientErrorResponseObject, error) {
	session, ok := sessionFrom(ctx)
	if !ok {
		return gen.ReportClientError401JSONResponse{UnauthorizedJSONResponse: gen.UnauthorizedJSONResponse(errorPayload(codeUnauthorized, "Нужно войти."))}, nil
	}
	body := request.Body
	if body == nil || strings.TrimSpace(body.Message) == "" {
		return gen.ReportClientError400JSONResponse{ErrorJSONResponse: gen.ErrorJSONResponse(errorPayload(codeBadRequest, "Нет текста ошибки."))}, nil
	}
	if !h.clientErrors.allow(session.PrincipalID, time.Now()) {
		return gen.ReportClientError429JSONResponse(errorPayload(codeRateLimited, "Слишком много отчётов.")), nil
	}

	kind := body.Kind
	if !kind.Valid() {
		kind = gen.ClientErrorReportKindError
	}
	userAgent, _ := ctx.Value(userAgentContextKey{}).(string)
	path, _, _ := strings.Cut(body.Path, "?")
	path, _, _ = strings.Cut(path, "#")
	attrs := []slog.Attr{
		slog.String("request_id", RequestIDFrom(ctx)),
		slog.String("user_id", session.PrincipalID),
		slog.String("kind", string(kind)),
		slog.String("path", cleanLine(path, clientErrorMaxPath)),
		slog.String("message", cleanLine(body.Message, clientErrorMaxMessage)),
		slog.String("stack", cleanText(body.Stack, clientErrorMaxStack)),
		slog.String("user_agent", cleanLine(userAgent, clientErrorMaxUserAgent)),
	}
	if body.ComponentStack != nil {
		attrs = append(attrs, slog.String("component_stack", cleanText(*body.ComponentStack, clientErrorMaxComponentStack)))
	}
	if body.AppVersion != nil {
		attrs = append(attrs, slog.String("app_version", cleanLine(*body.AppVersion, clientErrorMaxShort)))
	}
	h.deps.Logger.LogAttrs(ctx, slog.LevelError, clientErrorLogMessage, attrs...)
	return gen.ReportClientError204Response{}, nil
}

var (
	// URL parameters and fragments can carry sign-in data.
	reportURLTail = regexp.MustCompile(`(https?://[^\s?#)"']+)[?#][^\s):"']*`)
	reportSecret  = regexp.MustCompile(`(?i)(bearer\s+|cv_pat_|(?:token|hash|signature|code|initdata)=|tgWebApp\w+=)[^\s&)"']+`)
)

// cleanText removes credentials and control characters except line breaks and
// tabs, and cuts the value to limit characters.
func cleanText(value string, limit int) string {
	value = strings.ToValidUTF8(value, "")
	value = reportURLTail.ReplaceAllString(value, "$1")
	value = reportSecret.ReplaceAllString(value, "$1***")
	value = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp):
			return -1
		default:
			return r
		}
	}, value)
	if utf8.RuneCountInString(value) > limit {
		value = string([]rune(value)[:limit])
	}
	return value
}

// cleanLine is cleanText for a value that must stay on one line.
func cleanLine(value string, limit int) string {
	return cleanText(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(value), limit)
}
