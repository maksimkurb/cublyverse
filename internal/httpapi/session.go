package httpapi

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/auth"
)

// sessionContextKey stores the authenticated session of the request.
const sessionContextKey contextKey = 1

// withSession adds an authenticated session to the context.
func withSession(ctx context.Context, session auth.Session) context.Context {
	return context.WithValue(ctx, sessionContextKey, session)
}

// sessionFrom returns the session stored by sessionMiddleware.
func sessionFrom(ctx context.Context) (auth.Session, bool) {
	session, ok := ctx.Value(sessionContextKey).(auth.Session)
	return session, ok
}

// sessionMiddleware authenticates API requests.
//
// It never rejects a request just because it is anonymous: the sign-in endpoint
// and the health probe are public, and the session-protected handlers answer
// 401 themselves. What it does enforce:
//
//   - the CSRF rule for cookie sessions — together with SameSite=Lax, an HTML
//     form cannot forge a mutating request because it cannot send
//     application/json;
//   - the scope of a personal access token, and the fact that a token may not
//     manage tokens or change the profile.
func (h *handlers) sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.deps.Auth == nil {
			next.ServeHTTP(w, r)
			return
		}
		// The voice dialog WebSocket cannot carry an Authorization header
		// from a browser, so a Mini App Bearer session rides in the
		// Sec-WebSocket-Protocol subprotocol header (first offered
		// protocol). Translate it into the header ResolveSession reads —
		// only for this path, only when no header is present.
		if strings.HasSuffix(r.URL.Path, "/food/voice/ws") && r.Header.Get("Authorization") == "" {
			if protos := r.Header.Get("Sec-WebSocket-Protocol"); protos != "" {
				first, _, _ := strings.Cut(protos, ",")
				if token := strings.TrimSpace(first); token != "" {
					r.Header.Set("Authorization", "Bearer "+token)
				}
			}
		}
		session, ok := h.deps.Auth.ResolveSession(r.Context(), r)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if session.IsAPIToken() {
			scope, allowed := patPermission(r)
			switch {
			case !allowed:
				writeError(w, http.StatusForbidden, codeForbidden, msgTokenSessionOnly)
				return
			case scope != "" && !session.HasScope(scope):
				writeError(w, http.StatusForbidden, codeForbidden, msgTokenInsufficient)
				return
			}
		}
		if session.FromCookie && mutatesState(r.Method) && !isJSONRequest(r) && !isSameOriginBinaryUpload(r) {
			writeError(w, http.StatusForbidden, codeForbidden,
				"Изменяющие запросы с cookie-сессией должны быть в формате application/json")
			return
		}
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), session)))
	})
}

// patPermission maps a request of a personal access token to the scope it
// needs. allowed is false for operations a token may never perform: token
// management, profile changes and the session endpoints. A public operation
// returns an empty scope.
//
// The mapping lives in the middleware, not in the handlers, so a new operation
// cannot accidentally inherit the full rights of a token: an unmapped path is
// session-only.
func patPermission(r *http.Request) (scope string, allowed bool) {
	path := r.URL.Path
	switch {
	case path == "/health":
		return "", true
	case path == "/me" && r.Method == http.MethodGet:
		return auth.ScopeProfileRead, true
	case path == "/me":
		return "", false
	case path == "/tokens" || strings.HasPrefix(path, "/tokens/"):
		return "", false
	case strings.HasPrefix(path, "/reminders"):
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			return auth.ScopeRemindersRead, true
		}
		return auth.ScopeRemindersWrite, true
	default:
		return "", false
	}
}

// mutatesState reports whether a method changes server state.
func mutatesState(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return false
	default:
		return true
	}
}

// isSameOriginBinaryUpload reports whether the request is the voice stream's
// raw PCM upload from our own page. The JSON rule exists because an HTML form
// cannot send application/json; a form can only send urlencoded, multipart or
// text/plain, which stay refused here, and SameSite=Lax keeps the cookie off
// cross-site POSTs, so the same-origin check is the remaining guard: a
// cross-site caller (whose Origin is another host) is still refused.
func isSameOriginBinaryUpload(r *http.Request) bool {
	if !strings.HasSuffix(r.URL.Path, "/food/voice/stream") {
		return false
	}
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	// An HTML form can only send these three; everything else (raw PCM as
	// audio/L16 or octet-stream, ...) is out of a forged form's reach.
	switch mediaType {
	case "application/json", "application/x-www-form-urlencoded", "multipart/form-data", "text/plain":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		// Browsers always send Origin on a cross-origin POST; without it
		// only non-browser clients, which carry no cookie session from a
		// web page, reach here.
		origin = r.Header.Get("Referer")
	}
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// isJSONRequest reports whether the request declares a JSON body.
func isJSONRequest(r *http.Request) bool {
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mediaType == "application/json"
}
