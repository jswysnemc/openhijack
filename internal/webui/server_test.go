package webui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openhijack/internal/config"
	"openhijack/internal/proxy"
)

func writeWebTestConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `
mapped_model_id = "my-model"
auth_key = "test-auth"
current_config_index = 0

[[config_groups]]
name = "default"
provider = "openai_chat_completion"
api_url = "https://example.com"
model_id = "model-a"
api_key = "sk-test-1234567890"
middle_route = "/v1"
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestEmbeddedAssetsServed(t *testing.T) {
	cfgPath := writeWebTestConfig(t)
	srv := NewServer(Options{ConfigPath: cfgPath})
	handler := srv.Handler()

	for _, assetPath := range []string{"/", "/styles.css", "/components.css", "/ui.js", "/api.js", "/curl_builder.js", "/upstream_tester.js", "/editor.js", "/app.js"} {
		req := httptest.NewRequest(http.MethodGet, assetPath, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", assetPath, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", assetPath)
		}
	}
}

func TestConfigPutSavesAndHotReloadsProxy(t *testing.T) {
	cfgPath := writeWebTestConfig(t)
	proxySrv, err := proxy.NewProxyServer(proxy.ServeOptions{ConfigPath: cfgPath})
	if err != nil {
		t.Fatalf("new proxy server: %v", err)
	}

	webSrv := NewServer(Options{
		ConfigPath:  cfgPath,
		ProxyServer: proxySrv,
	})
	handler := webSrv.Handler()

	payload := map[string]interface{}{
		"config": config.Config{
			MappedModelID:      "reloaded-model",
			AuthKey:            "reloaded-auth",
			CurrentConfigIndex: 0,
			ConfigGroups: []config.ConfigGroup{
				{
					Name:        "opencode-go",
					Provider:    config.ProviderOpenAIChatCompletion,
					APIURL:      "https://opencode.ai/inference/go/openai",
					ModelID:     "kimi-k3",
					APIKey:      "sk-go-9876543210",
					MiddleRoute: "/v1",
					BodyOverrides: map[string]interface{}{
						"prompt_cache_key": "{{session_id}}",
					},
					HeaderOverrides: map[string]string{
						"x-opencode-session": "{{session_id}}",
					},
				},
			},
		},
	}

	raw, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"reloaded":true`) {
		t.Fatalf("expected reloaded=true in response: %s", rec.Body.String())
	}

	// 验证代理内存已热更新
	if got := proxySrv.CurrentConfig().MappedModelID; got != "reloaded-model" {
		t.Fatalf("proxy mapped_model_id = %q, want reloaded-model", got)
	}

	// 验证磁盘配置已持久化
	saved, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if got := saved.CurrentGroup().HeaderOverrides["x-opencode-session"]; got != "{{session_id}}" {
		t.Fatalf("persisted header override = %q, want {{session_id}}", got)
	}
}

func TestPresetsAndPreviewOverrideAPI(t *testing.T) {
	cfgPath := writeWebTestConfig(t)
	webSrv := NewServer(Options{ConfigPath: cfgPath})
	handler := webSrv.Handler()

	// 1. 验证预设列表包含 OpenCode Go
	reqPresets := httptest.NewRequest(http.MethodGet, "/api/presets", nil)
	recPresets := httptest.NewRecorder()
	handler.ServeHTTP(recPresets, reqPresets)
	if recPresets.Code != http.StatusOK {
		t.Fatalf("GET /api/presets status = %d", recPresets.Code)
	}
	if !strings.Contains(recPresets.Body.String(), "opencode-go") || !strings.Contains(recPresets.Body.String(), "x-opencode-session") {
		t.Fatalf("expected opencode-go preset in response: %s", recPresets.Body.String())
	}

	// 2. 验证覆写预览接口
	previewReq := `{
		"mapped_model_id": "my-model",
		"group": {
			"name": "opencode-go",
			"provider": "openai_chat_completion",
			"api_url": "https://opencode.ai/inference/go/openai",
			"model_id": "kimi-k3",
			"api_key": "sk-test-abcdef1234",
			"body_delete_fields": ["temperature"],
			"body_overrides": {"stream_options": {"include_usage": true}},
			"header_overrides": {"x-opencode-session": "{{session_id}}"}
		},
		"sample_body": {
			"model": "my-model",
			"temperature": 0.8,
			"messages": [{"role": "user", "content": "hi"}]
		}
	}`
	reqPrev := httptest.NewRequest(http.MethodPost, "/api/preview-override", strings.NewReader(previewReq))
	reqPrev.Header.Set("Content-Type", "application/json")
	recPrev := httptest.NewRecorder()
	handler.ServeHTTP(recPrev, reqPrev)

	if recPrev.Code != http.StatusOK {
		t.Fatalf("POST /api/preview-override status = %d, body = %s", recPrev.Code, recPrev.Body.String())
	}
	var respData struct {
		OK      bool                        `json:"ok"`
		Preview proxy.OverridePreviewResult `json:"preview"`
	}
	if err := json.Unmarshal(recPrev.Body.Bytes(), &respData); err != nil {
		t.Fatalf("unmarshal preview response: %v", err)
	}
	if _, exists := respData.Preview.Body["temperature"]; exists {
		t.Fatalf("expected temperature to be stripped from preview body: %#v", respData.Preview.Body)
	}
	streamOpts, ok := respData.Preview.Body["stream_options"].(map[string]interface{})
	if !ok || streamOpts["include_usage"] != true {
		t.Fatalf("expected stream_options.include_usage=true, got %#v", respData.Preview.Body)
	}
	if !strings.HasPrefix(respData.Preview.Headers["X-Opencode-Session"], "ses_") {
		t.Fatalf("expected resolved X-Opencode-Session header, got %#v", respData.Preview.Headers)
	}
}

func TestUpstreamModelsAndTestEndpoints(t *testing.T) {
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if got := r.Header.Get("Authorization"); got != "Bearer temp-test-key" {
				t.Fatalf("models auth = %q, want Bearer temp-test-key", got)
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"data":[{"id":"kimi-k3"},{"id":"glm-5.3"}]}`))
		case "/v1/chat/completions":
			if got := r.Header.Get("x-opencode-session"); !strings.HasPrefix(got, "ses_") {
				t.Fatalf("missing x-opencode-session header: %q", got)
			}
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode upstream body: %v", err)
			}
			if body["model"] != "kimi-k3" {
				t.Fatalf("upstream model = %v, want kimi-k3", body["model"])
			}
			if body["custom_flag"] != true {
				t.Fatalf("expected custom_flag override in test request: %#v", body)
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockUpstream.Close()

	cfgPath := writeWebTestConfig(t)
	webSrv := NewServer(Options{ConfigPath: cfgPath})
	handler := webSrv.Handler()

	// 1. 验证获取上游模型列表接口
	modelsReqBody := map[string]interface{}{
		"test_api_key": "temp-test-key",
		"group": config.ConfigGroup{
			Name:        "mock",
			Provider:    config.ProviderOpenAIChatCompletion,
			APIURL:      mockUpstream.URL,
			MiddleRoute: "/v1",
		},
	}
	rawModelsReq, _ := json.Marshal(modelsReqBody)
	reqModels := httptest.NewRequest(http.MethodPost, "/api/upstream/models", bytes.NewReader(rawModelsReq))
	recModels := httptest.NewRecorder()
	handler.ServeHTTP(recModels, reqModels)

	if recModels.Code != http.StatusOK {
		t.Fatalf("POST /api/upstream/models status = %d, body = %s", recModels.Code, recModels.Body.String())
	}
	if !strings.Contains(recModels.Body.String(), `"kimi-k3"`) || !strings.Contains(recModels.Body.String(), `"glm-5.3"`) {
		t.Fatalf("unexpected models response: %s", recModels.Body.String())
	}

	// 2. 验证测试上游对话接口
	testReqBody := map[string]interface{}{
		"test_api_key": "temp-test-key",
		"test_model":   "kimi-k3",
		"group": config.ConfigGroup{
			Name:             "mock",
			Provider:         config.ProviderOpenAIChatCompletion,
			APIURL:           mockUpstream.URL,
			MiddleRoute:      "/v1",
			TransparentModel: true,
			BodyOverrides:    map[string]interface{}{"custom_flag": true},
			HeaderOverrides:  map[string]string{"x-opencode-session": "{{session_id}}"},
		},
	}
	rawTestReq, _ := json.Marshal(testReqBody)
	reqTest := httptest.NewRequest(http.MethodPost, "/api/upstream/test", bytes.NewReader(rawTestReq))
	recTest := httptest.NewRecorder()
	handler.ServeHTTP(recTest, reqTest)

	if recTest.Code != http.StatusOK {
		t.Fatalf("POST /api/upstream/test status = %d, body = %s", recTest.Code, recTest.Body.String())
	}
	if !strings.Contains(recTest.Body.String(), `"ok":true`) || !strings.Contains(recTest.Body.String(), `"reply":"OK"`) {
		t.Fatalf("unexpected test response: %s", recTest.Body.String())
	}
}
