package httpapi

import (
	"net/http"
	"testing"
)

// The health diary is session-only over HTTP: health:read and health:write
// exist for MCP. A patPermission entry would open medical data to tokens.
func TestPatPermissionHasNoHealthEntry(t *testing.T) {
	const id = "/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c"
	for _, path := range []string{
		"/health-diary/diaries", "/health-diary/diaries" + id + "/readings", "/health-diary/diaries" + id + "/series",
		"/health-diary/diaries" + id + "/summary", "/health-diary/diaries" + id + "/access", "/health-diary/readings",
		"/health-diary/readings" + id, "/health-diary/profile", "/health-diary/shares", "/health-diary/people",
		"/health-diary/norms", "/health-diary/export",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			req, err := http.NewRequest(method, "http://x/api/v1"+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.URL.Path = path
			if scope, allowed := patPermission(req); allowed {
				t.Errorf("patPermission(%s %s) = (%q, true), want not allowed", method, path, scope)
			}
		}
	}
}
