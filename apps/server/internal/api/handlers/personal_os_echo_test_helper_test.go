package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/labstack/echo/v4"
)

type personalOSEchoTestAPI struct {
	t    *testing.T
	echo *echo.Echo
	huma huma.API
}

func newPersonalOSEchoTestAPIWithAuth(t *testing.T, h *PersonalOSHandler, withAuthMiddleware bool) *personalOSEchoTestAPI {
	t.Helper()
	e := echo.New()
	api := humaecho.NewV4WithGroup(e, e.Group("/api/v1"), huma.DefaultConfig("OpenPost Test", "1.0.0"))
	if withAuthMiddleware {
		h.RegisterRoutes(api)
	} else {
		h.registerRoutes(api, func(hctx huma.Context, next func(huma.Context)) {
			next(hctx)
		})
	}
	for _, r := range e.Routes() {
		if strings.Contains(r.Path, "/api/v1/api/v1") {
			t.Fatalf("detected double-prefixed Echo route: %s %s", r.Method, r.Path)
		}
	}
	return &personalOSEchoTestAPI{t: t, echo: e, huma: api}
}

func newPersonalOSEchoTestAPI(t *testing.T, h *PersonalOSHandler) *personalOSEchoTestAPI {
	return newPersonalOSEchoTestAPIWithAuth(t, h, false)
}

func (a *personalOSEchoTestAPI) OpenAPI() *huma.OpenAPI {
	return a.huma.OpenAPI()
}

func (a *personalOSEchoTestAPI) do(method, path string, args ...any) *httptest.ResponseRecorder {
	a.t.Helper()
	var bodyReader io.Reader
	hasBody := false
	headers := http.Header{}
	for _, arg := range args {
		switch v := arg.(type) {
		case string:
			if k, val, ok := strings.Cut(v, ":"); ok {
				headers.Add(strings.TrimSpace(k), strings.TrimSpace(val))
			}
		case io.Reader:
			bodyReader = v
			hasBody = true
		default:
			if v != nil {
				b, err := json.Marshal(v)
				if err != nil {
					a.t.Fatalf("marshal %s %s body: %v", method, path, err)
				}
				bodyReader = bytes.NewReader(b)
				hasBody = true
			}
		}
	}
	req := httptest.NewRequest(method, path, bodyReader)
	for k, vals := range headers {
		for _, val := range vals {
			req.Header.Add(k, val)
		}
	}
	if hasBody && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	a.echo.ServeHTTP(rec, req)
	return rec
}

func (a *personalOSEchoTestAPI) Get(path string, args ...any) *httptest.ResponseRecorder {
	return a.do(http.MethodGet, path, args...)
}

func (a *personalOSEchoTestAPI) Post(path string, args ...any) *httptest.ResponseRecorder {
	return a.do(http.MethodPost, path, args...)
}

func (a *personalOSEchoTestAPI) Put(path string, args ...any) *httptest.ResponseRecorder {
	return a.do(http.MethodPut, path, args...)
}

func (a *personalOSEchoTestAPI) Patch(path string, args ...any) *httptest.ResponseRecorder {
	return a.do(http.MethodPatch, path, args...)
}

func (a *personalOSEchoTestAPI) Delete(path string, args ...any) *httptest.ResponseRecorder {
	return a.do(http.MethodDelete, path, args...)
}
