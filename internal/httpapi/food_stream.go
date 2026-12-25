package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// foodStream serves GET /workspaces/{id}/food/stream as server-sent events.
// It is registered on apiMux (inside the session middleware) before the
// generated handler, like food_voice will be (DESIGN §1, §6), and excluded
// from the strict codegen (api/oapi-codegen.yaml).
//
// The handler checks the space with RequireApp (a foreign space or a space of
// another mini-app answers 404) and the week (a non-Monday answers 400); a
// personal access token never reaches it (the middleware answers 403 for
// unmapped paths). Headers disable buffering on the way; the stream ends when
// the client goes away, the session expires or is revoked, or the hub loses
// its listener.
func (h *handlers) foodStream(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.principalID(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, msgLoginRequired)
		return
	}
	workspaceID := r.PathValue("id")
	if h.deps.FoodHub == nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		return
	}
	week := r.URL.Query().Get("week")
	sub, err := h.deps.FoodHub.Subscribe(r.Context(), principal, workspaceID, week)
	switch {
	case errors.Is(err, workspace.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound, msgWorkspaceNotFound)
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, codeBadRequest, errFoodWeek(err))
		return
	}
	// Revalidate the session on every keepalive: an expired or revoked
	// session closes the stream, and the client refreshes its token and
	// reconnects. The check replays the same resolution the middleware did.
	token := auth.BearerToken(r)
	cookie, _ := r.Cookie(auth.SessionCookieName)
	sub.SetSessionCheck(func(ctx context.Context) bool {
		req, _ := http.NewRequest(http.MethodGet, r.URL.String(), nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		_, found := h.deps.Auth.ResolveSession(ctx, req)
		return found
	})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flush(w)

	notify := r.Context().Done()
	for {
		select {
		case <-notify:
			sub.Close()
			return
		case frame, open := <-sub.C:
			if !open {
				return
			}
			if _, err := w.Write(frame); err != nil {
				sub.Close()
				return
			}
			flush(w)
		}
	}
}

// errFoodWeek renders a bad week as the screen text.
func errFoodWeek(err error) string {
	if err == nil {
		return "Некорректный запрос"
	}
	return err.Error()
}

// flush pushes the buffered bytes to the client. The logging wrapper does not
// implement http.Flusher itself but hands out the underlying writer through
// Unwrap, so no Flush method is added to it (DESIGN §6).
func flush(w http.ResponseWriter) {
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.Flush()
	}
}
