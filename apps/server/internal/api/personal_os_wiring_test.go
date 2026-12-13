package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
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

	_, api := humatest.New(t)
	h := handlers.NewPersonalOSHandler(deps.Authenticator, deps.PersonalOSCoordinator)
	h.RegisterRoutes(api)

	spec := api.OpenAPI()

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
		fullPath := routePath
		if !strings.HasPrefix(fullPath, "/api/v1/") {
			fullPath = "/api/v1" + fullPath
		}
		item, ok := spec.Paths[fullPath]
		if !ok || item == nil {
			t.Fatalf("expected live Huma OpenAPI path %s to be registered", fullPath)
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
				t.Fatalf("expected live Huma OpenAPI operation %s %s to be registered", strings.ToUpper(method), fullPath)
			}
			if trimmed := strings.TrimSpace(liveOp.Summary); trimmed == "" || len(trimmed) > 95 {
				t.Fatalf("expected concise OG-safe Summary (1..95 chars) on %s %s, got len=%d (%q)", strings.ToUpper(method), fullPath, len(trimmed), trimmed)
			}
			opCount++

			if fragOp.Automation["access"] == "human_only" {
				humanOnlyCount++
				if liveOp.Extensions == nil {
					t.Fatalf("expected x-openpost-automation Extensions on human-only %s %s", strings.ToUpper(method), fullPath)
				}
				ext, ok := liveOp.Extensions["x-openpost-automation"].(map[string]any)
				if !ok {
					t.Fatalf("expected x-openpost-automation map on %s %s, got %#v", strings.ToUpper(method), fullPath, liveOp.Extensions["x-openpost-automation"])
				}
				if ext["access"] != "human_only" || ext["exposure"] != "disabled" {
					t.Fatalf("expected access=human_only & exposure=disabled on %s %s, got %#v", strings.ToUpper(method), fullPath, ext)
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
