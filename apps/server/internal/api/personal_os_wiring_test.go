package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
	"github.com/openpost/backend/internal/api/handlers"
	"github.com/openpost/backend/internal/services/personalos"
)

func TestPersonalOSStartupWiring_RouteDepsAndOpenAPI(t *testing.T) {
	coord := personalos.NewPipelineCoordinator(personalos.PipelineConfig{SandboxMode: true}, nil, nil)
	gw := personalos.NewAgentPublishGateway(nil)
	if coord == nil || gw == nil {
		t.Fatal("expected non-nil PersonalOSCoordinator and PersonalOSGateway")
	}

	deps := RouteDeps{
		PersonalOSCoordinator: coord,
		PersonalOSGateway:     gw,
	}

	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), OpenAPIConfig("1.0.0"))
	h := handlers.NewPersonalOSHandler(deps.Authenticator, deps.PersonalOSCoordinator)
	h.RegisterRoutes(api)

	// Guard against /api/v1/api/v1 double-prefix regressions on live Echo routes
	for _, r := range e.Routes() {
		if strings.Contains(r.Path, "/api/v1/api/v1") {
			t.Fatalf("detected double-prefixed Echo route: %s %s", r.Method, r.Path)
		}
	}

	// Verify live Echo routing matches /api/v1/personal-os/summary (401 auth boundary) and rejects /api/v1/api/v1/... (404)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/personal-os/summary", nil))
	if rec.Code == http.StatusNotFound {
		t.Fatalf("expected GET /api/v1/personal-os/summary to match registered Echo route (not 404), got %d: %s", rec.Code, rec.Body.String())
	}
	dupRec := httptest.NewRecorder()
	e.ServeHTTP(dupRec, httptest.NewRequest(http.MethodGet, "/api/v1/api/v1/personal-os/summary", nil))
	if dupRec.Code != http.StatusNotFound {
		t.Fatalf("expected double-prefixed GET /api/v1/api/v1/personal-os/summary to return 404, got %d", dupRec.Code)
	}

	spec := api.OpenAPI()
	for p := range spec.Paths {
		if strings.Contains(p, "/api/v1/api/v1") {
			t.Fatalf("detected double-prefixed OpenAPI path: %s", p)
		}
	}

	fragPath := filepath.Join("..", "..", "..", "web", "openapi.personal-os.fragment.json")
	rawFrag, err := os.ReadFile(fragPath)
	if err != nil {
		t.Fatalf("read %s: %v", fragPath, err)
	}

	var frag struct {
		Paths map[string]map[string]struct {
			OperationID string         `json:"operationId"`
			Automation  map[string]any `json:"x-openpost-automation"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rawFrag, &frag); err != nil {
		t.Fatalf("unmarshal %s: %v", fragPath, err)
	}

	if len(frag.Paths) != 29 {
		t.Fatalf("expected 29 Personal OS paths in OpenAPI fragment, got %d", len(frag.Paths))
	}

	opCount := 0
	humanOnlyCount := 0
	for routePath, methods := range frag.Paths {
		item := spec.Paths[routePath]
		if item == nil {
			t.Fatalf("expected live Huma OpenAPI path %s to be registered (got nil)", routePath)
		}
		for method, fragOp := range methods {
			var liveOp *huma.Operation
			switch strings.ToLower(method) {
			case "get":
				liveOp = item.Get
			case "post":
				liveOp = item.Post
			case "put":
				liveOp = item.Put
			case "patch":
				liveOp = item.Patch
			case "delete":
				liveOp = item.Delete
			default:
				continue
			}
			if liveOp == nil {
				t.Fatalf("expected live Huma OpenAPI operation %s %s to be registered", strings.ToUpper(method), routePath)
			}
			if trimmed := strings.TrimSpace(liveOp.Summary); trimmed == "" || len(trimmed) > 95 {
				t.Fatalf("expected concise OG-safe Summary (1..95 chars) on %s %s, got len=%d (%q)", strings.ToUpper(method), routePath, len(trimmed), trimmed)
			}
			opCount++

			if fragOp.Automation["access"] == "human_only" {
				humanOnlyCount++
				if liveOp.Extensions == nil {
					t.Fatalf("expected x-openpost-automation Extensions on human-only %s %s", strings.ToUpper(method), routePath)
				}
				ext, ok := liveOp.Extensions["x-openpost-automation"].(map[string]any)
				if !ok {
					t.Fatalf("expected x-openpost-automation map on %s %s, got %#v", strings.ToUpper(method), routePath, liveOp.Extensions["x-openpost-automation"])
				}
				if ext["access"] != "human_only" || ext["exposure"] != "disabled" {
					t.Fatalf("expected access=human_only & exposure=disabled on %s %s, got %#v", strings.ToUpper(method), routePath, ext)
				}
			}
		}
	}

	if opCount != 37 {
		t.Fatalf("expected 37 live Huma Personal OS operations matching fragment, got %d", opCount)
	}
	if humanOnlyCount != 5 {
		t.Fatalf("expected 5 human-only operations with x-openpost-automation disabled, got %d", humanOnlyCount)
	}
	if got := len(handlers.PersonalOSMCPTools()); got != 10 {
		t.Fatalf("expected 10 Personal OS MCP tools registered, got %d", got)
	}
}
