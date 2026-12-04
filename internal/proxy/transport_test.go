package proxy

import (
	"context"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"

	"openhijack/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func testTransportConfig() *config.Config {
	return &config.Config{
		MappedModelID: "mapped-model",
		ConfigGroups: []config.ConfigGroup{
			{
				Name:     "test",
				Provider: config.ProviderOpenAIChatCompletion,
				APIURL:   "https://example.com",
			},
		},
	}
}

func TestNewUpstreamTransportDisablesTLSVerificationWhenRequested(t *testing.T) {
	transport := NewUpstreamTransport(testTransportConfig(), false, true, log.New(io.Discard, "", 0))

	httpTransport, ok := transport.client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T", transport.client.Transport)
	}
	if httpTransport.TLSClientConfig == nil || !httpTransport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("expected TLS verification to be disabled")
	}
}

func TestForwardChatCompletionsUsesRequestContext(t *testing.T) {
	transport := NewUpstreamTransport(testTransportConfig(), false, false, log.New(io.Discard, "", 0))

	type contextKey string
	const key contextKey = "request-id"
	const value = "ctx-value"

	transport.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if got := req.Context().Value(key); got != value {
			t.Fatalf("context value = %v, want %q", got, value)
		}

		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		if !strings.Contains(string(body), `"model":"mapped-model"`) {
			t.Fatalf("expected mapped model in body: %s", string(body))
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	})

	ctx := context.WithValue(context.Background(), key, value)
	resp, err := transport.ForwardChatCompletions(ctx, "req-1", []byte(`{"model":"client-model","messages":[{"role":"user","content":"hi"}]}`), false)
	if err != nil {
		t.Fatalf("forward chat completions: %v", err)
	}
	defer resp.Body.Close()
}

func TestForwardChatCompletionsAppliesBodyAndHeaderOverrides(t *testing.T) {
	cfg := &config.Config{
		MappedModelID: "mapped-model",
		ConfigGroups: []config.ConfigGroup{
			{
				Name:        "opencode-go",
				Provider:    config.ProviderOpenAIChatCompletion,
				APIURL:      "https://opencode.ai/inference/go/openai",
				ModelID:     "kimi-k3",
				APIKey:      "sk-go-1234567890",
				MiddleRoute: "/v1",
				BodyOverrides: map[string]interface{}{
					"prompt_cache_key": "{{session_id}}",
					"stream_options": map[string]interface{}{
						"include_usage": true,
					},
				},
				BodyDeleteFields: []string{"temperature"},
				HeaderOverrides: map[string]string{
					"x-opencode-session": "{{session_id}}",
					"User-Agent":         "openhijack-coding-agent/1.0",
				},
			},
		},
	}

	transport := NewUpstreamTransport(cfg, false, false, log.New(io.Discard, "", 0))
	transport.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if got := req.Header.Get("User-Agent"); got != "openhijack-coding-agent/1.0" {
			t.Fatalf("User-Agent = %q, want openhijack-coding-agent/1.0", got)
		}
		if got := req.Header.Get("x-opencode-session"); !strings.HasPrefix(got, "ses_") {
			t.Fatalf("x-opencode-session = %q, want ses_*", got)
		}

		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		text := string(body)
		if strings.Contains(text, `"temperature"`) {
			t.Fatalf("expected temperature to be removed: %s", text)
		}
		if !strings.Contains(text, `"include_usage":true`) {
			t.Fatalf("expected include_usage override: %s", text)
		}
		if !strings.Contains(text, `"model":"kimi-k3"`) {
			t.Fatalf("expected target model kimi-k3: %s", text)
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"choices":[]}`)),
		}, nil
	})

	resp, meta, err := transport.ForwardChatCompletionsWithMeta(
		context.Background(),
		"req-ov",
		[]byte(`{"model":"mapped-model","temperature":0.7,"messages":[{"role":"user","content":"hello"}]}`),
		true,
		nil,
	)
	if err != nil {
		t.Fatalf("forward with overrides: %v", err)
	}
	defer resp.Body.Close()

	if !meta.OverrideSummary.BodyModified {
		t.Fatal("expected OverrideSummary.BodyModified to be true")
	}
	if len(meta.OverrideSummary.AppliedHeaders) != 2 {
		t.Fatalf("applied headers = %v, want 2 items", meta.OverrideSummary.AppliedHeaders)
	}
}

func TestForwardChatCompletionsTransparentModeKeepsModelAndPassthroughAuth(t *testing.T) {
	cfg := &config.Config{
		MappedModelID: "mapped-model",
		ConfigGroups: []config.ConfigGroup{
			{
				Name:                 "transparent-go",
				Provider:             config.ProviderOpenAIChatCompletion,
				APIURL:               "https://opencode.ai/inference/go/openai",
				ModelID:              "should-not-overwrite",
				APIKey:               "should-not-overwrite-key",
				MiddleRoute:          "/v1",
				TransparentModel:     true,
				PassthroughAuth:      true,
				DisablePromptCapture: true,
				BodyOverrides: map[string]interface{}{
					"stream_options": map[string]interface{}{"include_usage": true},
				},
			},
		},
	}

	transport := NewUpstreamTransport(cfg, false, false, log.New(io.Discard, "", 0))
	transport.client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if got := req.Header.Get("Authorization"); got != "Bearer client-real-token" {
			t.Fatalf("Authorization = %q, want Bearer client-real-token", got)
		}
		body, _ := io.ReadAll(req.Body)
		text := string(body)
		if !strings.Contains(text, `"model":"deepseek-v4"`) {
			t.Fatalf("expected original model deepseek-v4 to be preserved: %s", text)
		}
		if !strings.Contains(text, `"include_usage":true`) {
			t.Fatalf("expected body override to apply in transparent mode: %s", text)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"choices":[]}`)),
		}, nil
	})

	incoming := http.Header{}
	incoming.Set("Authorization", "Bearer client-real-token")

	resp, _, err := transport.ForwardChatCompletionsWithMeta(
		context.Background(),
		"req-transparent",
		[]byte(`{"model":"deepseek-v4","messages":[{"role":"system","content":"keep me"},{"role":"user","content":"hi"}]}`),
		false,
		incoming,
	)
	if err != nil {
		t.Fatalf("transparent forward: %v", err)
	}
	defer resp.Body.Close()

	if len(transport.PromptStore().ListAll()) != 0 {
		t.Fatal("expected prompt capture to be disabled in transparent mode")
	}
}
