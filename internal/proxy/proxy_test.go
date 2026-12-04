package proxy

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeProxyConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestSetupRoutesServesDefaultOpenAIModelsPath(t *testing.T) {
	path := writeProxyConfig(t, `
mapped_model_id = "mapped-model"

[[config_groups]]
name = "test"
provider = "openai_chat_completion"
api_url = "https://example.com"
`)

	server, err := NewProxyServer(ServeOptions{ConfigPath: path})
	if err != nil {
		t.Fatalf("new proxy server: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec := httptest.NewRecorder()
	server.setupRoutes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "mapped-model") {
		t.Fatalf("expected mapped model in response: %s", rec.Body.String())
	}
}

func TestHandleOtherRequiresAuthentication(t *testing.T) {
	path := writeProxyConfig(t, `
mapped_model_id = "mapped-model"
auth_key = "secret"

[[config_groups]]
name = "test"
provider = "openai_chat_completion"
api_url = "https://example.com"
`)

	server, err := NewProxyServer(ServeOptions{ConfigPath: path})
	if err != nil {
		t.Fatalf("new proxy server: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(`{"input":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	server.setupRoutes().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestReloadConfigUpdatesMappedModelAndAuthDynamically(t *testing.T) {
	path := writeProxyConfig(t, `
mapped_model_id = "old-model"
auth_key = "old-key"

[[config_groups]]
name = "g1"
provider = "openai_chat_completion"
api_url = "https://example.com"
`)

	server, err := NewProxyServer(ServeOptions{ConfigPath: path})
	if err != nil {
		t.Fatalf("new proxy server: %v", err)
	}

	nextCfg := server.CurrentConfig()
	nextCfg.MappedModelID = "new-model"
	nextCfg.AuthKey = "new-key"
	if err := server.ReloadConfig(nextCfg); err != nil {
		t.Fatalf("reload config: %v", err)
	}

	handler := server.setupRoutes()

	// 旧密钥应被拒绝
	reqOld := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqOld.Header.Set("Authorization", "Bearer old-key")
	recOld := httptest.NewRecorder()
	handler.ServeHTTP(recOld, reqOld)
	if recOld.Code != http.StatusUnauthorized {
		t.Fatalf("old auth key status = %d, want %d", recOld.Code, http.StatusUnauthorized)
	}

	// 新密钥应返回新模型
	reqNew := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqNew.Header.Set("Authorization", "Bearer new-key")
	recNew := httptest.NewRecorder()
	handler.ServeHTTP(recNew, reqNew)
	if recNew.Code != http.StatusOK {
		t.Fatalf("new auth key status = %d, want %d", recNew.Code, http.StatusOK)
	}
	if !strings.Contains(recNew.Body.String(), "new-model") {
		t.Fatalf("expected new-model in response: %s", recNew.Body.String())
	}
}

func TestTransparentModelsForwardsToUpstreamWithoutLocalAuthBlock(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Fatalf("upstream path = %q, want /v1/models", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer user-upstream-key" {
			t.Fatalf("upstream auth = %q, want Bearer user-upstream-key", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"object":"list","data":[{"id":"kimi-k3"}]}`))
	}))
	defer upstream.Close()

	path := writeProxyConfig(t, `
mapped_model_id = "ignored-mapped"
auth_key = "local-secret-should-be-skipped"

[[config_groups]]
name = "transparent"
provider = "openai_chat_completion"
api_url = "`+upstream.URL+`"
middle_route = "/v1"
transparent_model = true
passthrough_auth = true
disable_prompt_capture = true
`)

	server, err := NewProxyServer(ServeOptions{ConfigPath: path})
	if err != nil {
		t.Fatalf("new proxy server: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer user-upstream-key")
	rec := httptest.NewRecorder()
	server.setupRoutes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "kimi-k3") {
		t.Fatalf("expected upstream model list to pass through, got: %s", rec.Body.String())
	}
}
