package proxy

import (
	"net/http"
	"strings"
	"testing"

	"openhijack/internal/config"
)

func TestApplyBodyOverridesDeepMergeAndDelete(t *testing.T) {
	reqData := map[string]interface{}{
		"model":       "client-model",
		"temperature": 0.7,
		"stream_options": map[string]interface{}{
			"existing": "keep",
		},
		"reasoning": map[string]interface{}{
			"effort": "low",
			"budget": 100,
		},
	}

	group := &config.ConfigGroup{
		BodyDeleteFields: []string{"temperature", "reasoning.effort"},
		BodyOverrides: map[string]interface{}{
			"stream_options": map[string]interface{}{
				"include_usage": true,
			},
			"prompt_cache_key": "{{session_id}}",
		},
	}

	summary := ApplyBodyOverrides(reqData, group)
	if !summary.BodyModified {
		t.Fatal("expected body to be modified")
	}
	if _, exists := reqData["temperature"]; exists {
		t.Fatal("expected temperature field to be deleted")
	}
	reasoning := reqData["reasoning"].(map[string]interface{})
	if _, exists := reasoning["effort"]; exists {
		t.Fatal("expected nested reasoning.effort to be deleted")
	}
	if reasoning["budget"] != 100 {
		t.Fatalf("expected sibling field budget to remain, got %v", reasoning["budget"])
	}
	streamOpts := reqData["stream_options"].(map[string]interface{})
	if streamOpts["existing"] != "keep" || streamOpts["include_usage"] != true {
		t.Fatalf("unexpected deep merged stream_options: %#v", streamOpts)
	}
}

func TestApplyBodyOverridesDisabledSkipsChanges(t *testing.T) {
	reqData := map[string]interface{}{"temperature": 0.5}
	group := &config.ConfigGroup{
		BodyOverrideDisabled: true,
		BodyDeleteFields:     []string{"temperature"},
		BodyOverrides:        map[string]interface{}{"max_tokens": 1024},
	}

	summary := ApplyBodyOverrides(reqData, group)
	if summary.BodyModified {
		t.Fatal("expected disabled override to keep body unchanged")
	}
	if reqData["temperature"] != 0.5 {
		t.Fatalf("temperature changed unexpectedly: %v", reqData["temperature"])
	}
	if _, exists := reqData["max_tokens"]; exists {
		t.Fatal("max_tokens should not be added when disabled")
	}
}

func TestApplyHeaderOverridesResolvesSessionPlaceholder(t *testing.T) {
	headers := http.Header{}
	group := &config.ConfigGroup{
		HeaderOverrides: map[string]string{
			"x-opencode-session": "{{session_id}}",
			"User-Agent":         "openhijack-agent/1.0",
		},
	}

	applied := ApplyHeaderOverrides(headers, group, "ses_abcdef123456")
	if len(applied) != 2 {
		t.Fatalf("applied headers count = %d, want 2", len(applied))
	}
	if got := headers.Get("x-opencode-session"); got != "ses_abcdef123456" {
		t.Fatalf("x-opencode-session = %q, want ses_abcdef123456", got)
	}
	if got := headers.Get("User-Agent"); got != "openhijack-agent/1.0" {
		t.Fatalf("User-Agent = %q, want openhijack-agent/1.0", got)
	}
}

func TestPreviewOverridesMasksAPIKeyAndResolvesSession(t *testing.T) {
	cfg := &config.Config{MappedModelID: "mapped"}
	group := &config.ConfigGroup{
		Name:    "opencode-go",
		ModelID: "kimi-k3",
		APIKey:  "sk-secret-value-9999",
		BodyOverrides: map[string]interface{}{
			"prompt_cache_key": "{{session_id}}",
		},
		HeaderOverrides: map[string]string{
			"x-opencode-session": "{{session_id}}",
		},
	}

	preview := PreviewOverrides(cfg, group, map[string]interface{}{
		"model":    "mapped",
		"messages": []interface{}{map[string]interface{}{"role": "user", "content": "hello"}},
	})

	if preview.Body["model"] != "kimi-k3" {
		t.Fatalf("model = %v, want kimi-k3", preview.Body["model"])
	}
	cacheKey, _ := preview.Body["prompt_cache_key"].(string)
	if !strings.HasPrefix(cacheKey, "ses_") {
		t.Fatalf("expected resolved session id in prompt_cache_key, got %q", cacheKey)
	}
	if preview.Headers["X-Opencode-Session"] != cacheKey {
		t.Fatalf("header session = %q, want %q", preview.Headers["X-Opencode-Session"], cacheKey)
	}
	if strings.Contains(preview.Headers["Authorization"], "secret-value") {
		t.Fatalf("expected masked Authorization header, got %q", preview.Headers["Authorization"])
	}
}
