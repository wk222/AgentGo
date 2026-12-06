package studio

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/apps"
)

// The declaration AgentGo reads must be valid and must name routes the server really has; a mismatch would
// show up only when an agent calls it.
func TestAppDeclarationMatchesServerRoutes(t *testing.T) {
	decl, err := apps.LoadAppDeclaration(filepath.Join("..", "..", "cmd", "studio-app", apps.AppManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := decl.Validate(); err != nil {
		t.Fatalf("declaration: %v", err)
	}
	for _, a := range decl.Actions {
		if a.Name == "answer" || strings.Contains(a.Path, "answer") {
			t.Fatalf("sign-off must stay with people, but %q is offered to agents", a.Name)
		}
	}
	h := (&Server{}).Handler()
	for _, a := range append([]apps.AppActionDeclaration{{Name: "health", Method: "GET", Path: decl.Health}}, decl.Actions...) {
		method := strings.ToUpper(a.Method)
		if method == "" {
			method = http.MethodPost
		}
		_, pattern := h.(*http.ServeMux).Handler(httptest.NewRequest(method, a.Path, nil))
		if pattern == "" {
			t.Errorf("action %q (%s %s) has no route in the server", a.Name, method, a.Path)
		}
	}
}
