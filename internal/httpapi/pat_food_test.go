package httpapi

import (
	"net/http"
	"testing"
)

// The food module is session-only over HTTP: food:read and food:propose exist
// for MCP. A patPermission entry for /food would silently open the routes to
// tokens, so this test fails when one appears.
func TestPatPermissionHasNoFoodEntry(t *testing.T) {
	paths := []string{
		"/food",
		"/food/plan",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/recipes/1",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/pantry",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/pantry/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/adjust",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/pantry/batches/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/undo",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/recipes",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/recipes/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/generate",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/alternatives",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/writeoff",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/cooked",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/skip",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/reopen",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/move",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/2026-12-14/dinner/next-lunch",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/comments",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/plan/comments/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/recipes/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/feedback",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/favorites/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/stream",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/voice",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/voice/livekit",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/manual",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/manual/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/manual/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/adjust",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/ing:6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/override",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/ing:6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/bought",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/export",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/share",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/shopping/widget",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/ingredients",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/prefs",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/prefs/me",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/proposals",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/proposals/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/proposals/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/apply",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/proposals/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/reject",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/proposals/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/apply-personal",
		"/workspaces/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c/food/proposals/6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3d/drop-personal",
	}
	methods := []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	for _, path := range paths {
		for _, method := range methods {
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
