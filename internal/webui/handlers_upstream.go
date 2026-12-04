package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"openhijack/internal/config"
	"openhijack/internal/proxy"
)

const upstreamTestTimeout = 30 * time.Second

// handleUpstreamModels 向当前编辑的配置组上游获取可用模型列表。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handleUpstreamModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}

	// 1. 解析目标配置组与可选临时测试密钥
	var req struct {
		Group               config.ConfigGroup `json:"group"`
		TestAPIKey          string             `json:"test_api_key"`
		PromptCacheBucketID string             `json:"prompt_cache_bucket_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("请求 JSON 解析失败: %v", err))
		return
	}
	if strings.TrimSpace(req.Group.APIURL) == "" {
		writeAPIError(w, http.StatusBadRequest, "请先填写上游 API 基础地址")
		return
	}

	// 2. 构造上游模型列表请求并附带鉴权与配置组请求头覆写
	req.Group.MiddleRoute = strings.TrimRight(strings.TrimSpace(req.Group.MiddleRoute), "/")
	targetURL := req.Group.FullAPIURL("models")
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTestTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("构造上游请求失败: %v", err))
		return
	}
	httpReq.Header.Set("Accept", "application/json")
	if apiKey := chooseEffectiveAPIKey(req.TestAPIKey, req.Group.APIKey); apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	sessionID := proxy.DeriveStableSessionID(nil, req.PromptCacheBucketID)
	proxy.ApplyHeaderOverrides(httpReq.Header, &req.Group, sessionID)

	// 3. 发起上游请求并解析模型 ID 列表
	start := time.Now()
	client := &http.Client{Timeout: upstreamTestTimeout}
	resp, err := client.Do(httpReq)
	durationMs := time.Since(start).Milliseconds()
	if err != nil {
		s.logger.Printf("【Web控制台】【获取上游模型失败】url=%s err=%v", targetURL, err)
		writeAPIError(w, http.StatusBadGateway, fmt.Sprintf("请求上游失败: %v", err))
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode != http.StatusOK {
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":          false,
			"status_code": resp.StatusCode,
			"duration_ms": durationMs,
			"url":         targetURL,
			"error":       fmt.Sprintf("上游返回 HTTP %d: %s", resp.StatusCode, truncateText(string(respBody), 400)),
		})
		return
	}

	models := extractModelIDs(respBody)
	s.logger.Printf("【Web控制台】【获取上游模型】url=%s count=%d duration=%dms", targetURL, len(models), durationMs)
	writeAPIJSON(w, http.StatusOK, map[string]interface{}{
		"ok":          true,
		"status_code": resp.StatusCode,
		"duration_ms": durationMs,
		"url":         targetURL,
		"models":      models,
	})
}

// handleUpstreamTest 按当前配置组覆写规则向上游发送一次最小对话请求以验证连通性与覆写效果。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handleUpstreamTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}

	// 1. 解析测试参数
	var req struct {
		Group               config.ConfigGroup `json:"group"`
		MappedModelID       string             `json:"mapped_model_id"`
		PromptCacheBucketID string             `json:"prompt_cache_bucket_id"`
		TestAPIKey          string             `json:"test_api_key"`
		TestModel           string             `json:"test_model"`
		Prompt              string             `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("请求 JSON 解析失败: %v", err))
		return
	}
	if strings.TrimSpace(req.Group.APIURL) == "" {
		writeAPIError(w, http.StatusBadRequest, "请先填写上游 API 基础地址")
		return
	}

	// 2. 确定本次测试使用的模型名与基础请求体
	modelID := strings.TrimSpace(req.TestModel)
	if !req.Group.TransparentModel && strings.TrimSpace(req.Group.ModelID) != "" {
		modelID = strings.TrimSpace(req.Group.ModelID)
	}
	if modelID == "" {
		modelID = strings.TrimSpace(req.Group.ModelID)
	}
	if modelID == "" {
		modelID = strings.TrimSpace(req.MappedModelID)
	}
	if modelID == "" {
		writeAPIError(w, http.StatusBadRequest, "请先填写测试模型名或上游目标模型 ID")
		return
	}

	promptText := strings.TrimSpace(req.Prompt)
	if promptText == "" {
		promptText = "Reply with OK only."
	}

	reqBody := map[string]interface{}{
		"model":  modelID,
		"stream": false,
		"messages": []interface{}{
			map[string]interface{}{
				"role":    "user",
				"content": promptText,
			},
		},
	}

	// 3. 完整应用配置组的请求体覆写与占位符解析
	sessionID := proxy.DeriveStableSessionID(reqBody, req.PromptCacheBucketID)
	summary := proxy.ApplyBodyOverrides(reqBody, &req.Group)
	proxy.ResolvePlaceholdersInMap(reqBody, sessionID)

	encodedBody, err := json.Marshal(reqBody)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("序列化测试请求体失败: %v", err))
		return
	}

	// 4. 构造发往上游 chat/completions 的 HTTP 请求与请求头覆写
	req.Group.MiddleRoute = strings.TrimRight(strings.TrimSpace(req.Group.MiddleRoute), "/")
	targetURL := req.Group.FullAPIURL("chat/completions")
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTestTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(encodedBody))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("创建测试请求失败: %v", err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey := chooseEffectiveAPIKey(req.TestAPIKey, req.Group.APIKey); apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	summary.AppliedHeaders = proxy.ApplyHeaderOverrides(httpReq.Header, &req.Group, sessionID)

	// 5. 发起请求并采集响应耗时、回复摘要与错误信息
	start := time.Now()
	client := &http.Client{Timeout: upstreamTestTimeout}
	resp, err := client.Do(httpReq)
	durationMs := time.Since(start).Milliseconds()
	if err != nil {
		s.logger.Printf("【Web控制台】【测试上游失败】url=%s model=%s err=%v", targetURL, modelID, err)
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":               false,
			"url":              targetURL,
			"model":            modelID,
			"duration_ms":      durationMs,
			"sent_headers":     sanitizeUpstreamHeaders(httpReq.Header),
			"sent_body":        reqBody,
			"override_summary": summary,
			"error":            fmt.Sprintf("连接上游失败: %v", err),
		})
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	replyText := extractAssistantReply(respBody)
	success := resp.StatusCode >= 200 && resp.StatusCode < 300

	s.logger.Printf("【Web控制台】【测试上游完成】url=%s model=%s status=%d duration=%dms", targetURL, modelID, resp.StatusCode, durationMs)
	result := map[string]interface{}{
		"ok":               success,
		"status_code":      resp.StatusCode,
		"url":              targetURL,
		"model":            modelID,
		"duration_ms":      durationMs,
		"reply":            replyText,
		"raw_response":     truncateText(string(respBody), 1200),
		"sent_headers":     sanitizeUpstreamHeaders(httpReq.Header),
		"sent_body":        reqBody,
		"override_summary": summary,
	}
	if !success {
		result["error"] = fmt.Sprintf("上游返回 HTTP %d", resp.StatusCode)
	}
	writeAPIJSON(w, http.StatusOK, result)
}

func chooseEffectiveAPIKey(testKey string, groupKey string) string {
	if k := strings.TrimSpace(testKey); k != "" {
		return k
	}
	return strings.TrimSpace(groupKey)
}

func extractModelIDs(raw []byte) []string {
	seen := make(map[string]struct{})
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" {
			seen[id] = struct{}{}
		}
	}

	// 1. 标准 OpenAI { "data": [ { "id": "..." } ] } 或 { "models": [...] }
	var obj map[string]interface{}
	if err := json.Unmarshal(raw, &obj); err == nil {
		for _, field := range []string{"data", "models"} {
			if arr, ok := obj[field].([]interface{}); ok {
				for _, item := range arr {
					if m, ok := item.(map[string]interface{}); ok {
						if id, ok := m["id"].(string); ok {
							add(id)
						} else if name, ok := m["name"].(string); ok {
							add(name)
						}
					} else if s, ok := item.(string); ok {
						add(s)
					}
				}
			}
		}
	}

	// 2. 兼容直接返回对象数组或字符串数组的上游接口
	if len(seen) == 0 {
		var arr []interface{}
		if err := json.Unmarshal(raw, &arr); err == nil {
			for _, item := range arr {
				if m, ok := item.(map[string]interface{}); ok {
					if id, ok := m["id"].(string); ok {
						add(id)
					}
				} else if s, ok := item.(string); ok {
					add(s)
				}
			}
		}
	}

	list := make([]string, 0, len(seen))
	for id := range seen {
		list = append(list, id)
	}
	sort.Strings(list)
	return list
}

func extractAssistantReply(raw []byte) string {
	var resp map[string]interface{}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return ""
	}
	choices, ok := resp["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return ""
	}
	first, ok := choices[0].(map[string]interface{})
	if !ok {
		return ""
	}
	msg, ok := first["message"].(map[string]interface{})
	if !ok {
		return ""
	}
	if content, ok := msg["content"].(string); ok && strings.TrimSpace(content) != "" {
		return strings.TrimSpace(content)
	}
	if reasoning, ok := msg["reasoning_content"].(string); ok && strings.TrimSpace(reasoning) != "" {
		return strings.TrimSpace(reasoning)
	}
	return ""
}

func sanitizeUpstreamHeaders(headers http.Header) map[string]string {
	out := make(map[string]string, len(headers))
	for k, vals := range headers {
		joined := strings.Join(vals, ", ")
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "X-Api-Key") {
			if strings.HasPrefix(strings.ToLower(joined), "bearer ") {
				out[k] = "Bearer " + proxy.MaskSecret(strings.TrimSpace(joined[7:]))
			} else {
				out[k] = proxy.MaskSecret(joined)
			}
			continue
		}
		out[k] = joined
	}
	return out
}

func truncateText(text string, maxLen int) string {
	if len(text) <= maxLen {
		return text
	}
	return text[:maxLen] + "..."
}
