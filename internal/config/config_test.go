package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadRejectsUnsupportedProvider(t *testing.T) {
	path := writeConfigFile(t, `
mapped_model_id = "mapped"

[[config_groups]]
name = "test"
provider = "anthropic"
api_url = "https://example.com"
`)

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected unsupported provider error")
	}
	if !strings.Contains(err.Error(), "尚未实现") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadRejectsUnknownProvider(t *testing.T) {
	path := writeConfigFile(t, `
mapped_model_id = "mapped"

[[config_groups]]
name = "test"
provider = "made_up"
api_url = "https://example.com"
`)

	_, err := Load(path)
	if err == nil {
		t.Fatal("expected unknown provider error")
	}
	if !strings.Contains(err.Error(), "不支持的 provider") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadNormalizesOpenAIAlias(t *testing.T) {
	path := writeConfigFile(t, `
mapped_model_id = "mapped"

[[config_groups]]
name = "test"
provider = "openai"
api_url = "https://example.com"
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got := cfg.CurrentGroup().Provider; got != ProviderOpenAIChatCompletion {
		t.Fatalf("provider = %q, want %q", got, ProviderOpenAIChatCompletion)
	}
}

func TestSaveAndLoadOverridesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	input := &Config{
		MappedModelID:       "mapped-model",
		AuthKey:             "secret-key",
		CurrentConfigIndex:  0,
		PromptCacheBucketID: "bucket-1",
		ConfigGroups: []ConfigGroup{
			{
				Name:        "opencode-go",
				Provider:    ProviderOpenAIChatCompletion,
				APIURL:      "https://opencode.ai/inference/go/openai",
				ModelID:     "kimi-k3",
				APIKey:      "sk-test-12345678",
				MiddleRoute: "/v1/",
				BodyOverrides: map[string]interface{}{
					"prompt_cache_key": "{{session_id}}",
					"stream_options": map[string]interface{}{
						"include_usage": true,
					},
				},
				BodyDeleteFields: []string{" temperature ", ""},
				HeaderOverrides: map[string]string{
					"x-opencode-session": "{{session_id}}",
					"User-Agent":         "openhijack-agent/1.0",
				},
			},
		},
	}

	if err := Save(path, input); err != nil {
		t.Fatalf("save config: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}

	group := loaded.CurrentGroup()
	if group.MiddleRoute != "/v1" {
		t.Fatalf("middle_route = %q, want /v1", group.MiddleRoute)
	}
	if len(group.BodyDeleteFields) != 1 || group.BodyDeleteFields[0] != "temperature" {
		t.Fatalf("unexpected body_delete_fields: %#v", group.BodyDeleteFields)
	}
	if got := group.HeaderOverrides["x-opencode-session"]; got != "{{session_id}}" {
		t.Fatalf("header override = %q, want {{session_id}}", got)
	}
	streamOpts, ok := group.BodyOverrides["stream_options"].(map[string]interface{})
	if !ok || streamOpts["include_usage"] != true {
		t.Fatalf("unexpected body_overrides: %#v", group.BodyOverrides)
	}
}

func TestNormalizeHijackHostExtractsHostnameFromURL(t *testing.T) {
	cases := map[string]string{
		"":                                    DefaultHijackHost,
		"api.openai.com":                      "api.openai.com",
		"https://api.anthropic.com/v1/models": "api.anthropic.com",
		"https://API.Example.com:443/v1":      "api.example.com",
	}
	for input, want := range cases {
		if got := NormalizeHijackHost(input); got != want {
			t.Fatalf("NormalizeHijackHost(%q) = %q, want %q", input, got, want)
		}
	}
}
