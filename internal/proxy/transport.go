package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"openhijack/internal/config"
)

// ForwardMeta 保存单次上游转发实际发出的元数据快照，供请求日志展示。
type ForwardMeta struct {
	GroupName       string
	UpstreamURL     string
	Model           string
	Stream          bool
	OverrideSummary OverrideSummary
	RequestHeaders  map[string]string
	RequestBody     string
}

// UpstreamTransport 负责向上游大模型服务转发请求并管理覆写与流式响应。
type UpstreamTransport struct {
	mu          sync.RWMutex
	client      *http.Client
	group       *config.ConfigGroup
	config      *config.Config
	promptSt    *SystemPromptStore
	debugMode   bool
	forceStream bool
	logger      *log.Logger
}

// NewUpstreamTransport 创建上游转发器实例。
// 传参：cfg 为当前配置，debugMode 是否输出调试详情，disableSSLStrict 是否跳过上游证书校验，logger 为日志输出器。
// 返回：初始化完成的 UpstreamTransport 指针。
func NewUpstreamTransport(cfg *config.Config, debugMode bool, disableSSLStrict bool, logger *log.Logger) *UpstreamTransport {
	snapshot := cfg.Clone()
	group := snapshot.CurrentGroup()

	// 1. 初始化 HTTP 连接池传输层
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	// 2. 按需放宽上游 TLS 证书校验
	if disableSSLStrict {
		transport.TLSClientConfig = &tls.Config{
			InsecureSkipVerify: true,
			MinVersion:         tls.VersionTLS12,
		}
	}

	client := &http.Client{
		Transport: transport,
		Timeout:   0,
	}

	return &UpstreamTransport{
		client:    client,
		group:     group,
		config:    snapshot,
		promptSt:  NewSystemPromptStore(),
		debugMode: debugMode,
		logger:    logger,
	}
}

// SetForceStream 设置是否强制向上游发起流式请求。
// 传参：enabled 为是否启用强制流模式。
func (t *UpstreamTransport) SetForceStream(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.forceStream = enabled
}

// UpdateConfig 并发安全地热更新上游转发器持有的配置副本。
// 传参：cfg 为最新的合法配置对象。
func (t *UpstreamTransport) UpdateConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	snapshot := cfg.Clone()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.config = snapshot
	t.group = snapshot.CurrentGroup()
}

// snapshotConfig 读取当前配置与激活配置组的并发安全快照。
// 返回：配置副本、当前激活组副本与强制流标记。
func (t *UpstreamTransport) snapshotConfig() (*config.Config, *config.ConfigGroup, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cfg := t.config
	group := t.group
	forceStream := t.forceStream
	return cfg, group, forceStream
}

// PromptStore 返回内部系统提示词存储实例。
// 返回：SystemPromptStore 指针。
func (t *UpstreamTransport) PromptStore() *SystemPromptStore {
	return t.promptSt
}

// ForwardChatCompletions 转发 OpenAI 兼容的 Chat Completions 请求到上游服务。
// 传参：ctx 为请求上下文，requestID 为链路标识，body 为原始请求体，isStream 为客户端是否请求流式输出。
// 返回：上游 HTTP 响应与可能发生的错误。
func (t *UpstreamTransport) ForwardChatCompletions(ctx context.Context, requestID string, body []byte, isStream bool) (*http.Response, error) {
	resp, _, err := t.ForwardChatCompletionsWithMeta(ctx, requestID, body, isStream, nil)
	return resp, err
}

// ForwardChatCompletionsWithMeta 转发 Chat Completions 请求并返回完整覆写与转发元数据快照。
// 传参：ctx 为请求上下文，requestID 为链路标识，body 为原始请求体，isStream 为客户端流式标记，incomingHeaders 为客户端原始请求头。
// 返回：上游 HTTP 响应、转发元数据快照与可能发生的错误。
func (t *UpstreamTransport) ForwardChatCompletionsWithMeta(ctx context.Context, requestID string, body []byte, isStream bool, incomingHeaders http.Header) (*http.Response, ForwardMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	cfg, group, forceStream := t.snapshotConfig()

	// 1. 解析客户端 JSON 请求体
	var reqData map[string]interface{}
	if err := json.Unmarshal(body, &reqData); err != nil {
		return nil, ForwardMeta{}, fmt.Errorf("解析请求 JSON 失败: %w", err)
	}

	// 2. 非透明模型模式下执行模型 ID 映射，透明模式保留客户端原始 model
	targetModel := ""
	if m, ok := reqData["model"].(string); ok {
		targetModel = m
	}
	if !group.TransparentModel {
		targetModel = cfg.TargetModelID()
		reqData["model"] = targetModel
	}

	// 3. 仅在未禁用提示词拦截时执行系统提示词收录与覆盖
	if !group.DisablePromptCapture {
		t.applySystemPromptOverrides(requestID, reqData)
	}

	// 4. 仅在客户端请求流式或命令行强制流模式时设置 stream=true
	effectiveStream := isStream || forceStream
	if forceStream {
		reqData["stream"] = true
	} else if isStream {
		reqData["stream"] = true
	}

	// 5. 推导稳定会话标识并执行请求体覆写及占位符替换
	sessionID := resolveRequestSessionID(incomingHeaders, reqData, cfg.PromptCacheBucketID)
	overrideSummary := ApplyBodyOverrides(reqData, group)
	resolvePlaceholdersInMap(reqData, sessionID)

	// 6. 若覆写显式修改了 stream 字段，则以最终请求体中的值为准
	if streamVal, ok := reqData["stream"]; ok {
		effectiveStream = ToBool(streamVal)
	}
	finalModel := targetModel
	if m, ok := reqData["model"].(string); ok && m != "" {
		finalModel = m
	}

	// 7. 序列化最终请求体并在调试模式下打印
	modifiedBody, err := json.Marshal(reqData)
	if err != nil {
		return nil, ForwardMeta{}, fmt.Errorf("序列化请求失败: %w", err)
	}
	if t.debugMode {
		reqJSON, _ := json.MarshalIndent(reqData, "", "  ")
		t.logger.Printf("【代理转发】【调试请求体】[%s]\n%s", requestID, string(reqJSON))
	}

	// 8. 构建发往上游的 HTTP 请求与请求头
	upstreamURL := group.FullAPIURL("chat/completions")
	t.logger.Printf("【代理转发】【发起上游请求】[%s] url=%s model=%s transparent_model=%v body_override=%v", requestID, upstreamURL, finalModel, group.TransparentModel, overrideSummary.BodyModified)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(modifiedBody))
	if err != nil {
		return nil, ForwardMeta{}, fmt.Errorf("创建上游请求失败: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	applyUpstreamAuthHeader(req.Header, incomingHeaders, group)
	if effectiveStream {
		req.Header.Set("Accept", "text/event-stream")
	}

	// 9. 透传客户端原生会话头并应用配置组的自定义请求头覆写
	preserveSessionHeaders(incomingHeaders, req.Header)
	overrideSummary.AppliedHeaders = ApplyHeaderOverrides(req.Header, group, sessionID)

	meta := ForwardMeta{
		GroupName:       group.Name,
		UpstreamURL:     upstreamURL,
		Model:           finalModel,
		Stream:          effectiveStream,
		OverrideSummary: overrideSummary,
		RequestHeaders:  sanitizeHeadersForLog(req.Header),
		RequestBody:     string(modifiedBody),
	}

	// 9. 执行上游 HTTP 调用
	resp, err := t.client.Do(req)
	return resp, meta, err
}

// resolveRequestSessionID 优先从客户端请求头获取会话 ID，缺失时从请求内容推导稳定标识。
// 传参：incoming 为客户端请求头，reqData 为请求体 JSON 对象，bucketID 为全局缓存桶 ID。
// 返回：可用于路由与缓存亲和的会话标识字符串。
func resolveRequestSessionID(incoming http.Header, reqData map[string]interface{}, bucketID string) string {
	if incoming != nil {
		for _, key := range []string{"X-Opencode-Session", "X-Session-Id", "Session-Id"} {
			if val := strings.TrimSpace(incoming.Get(key)); val != "" {
				return val
			}
		}
	}
	return DeriveStableSessionID(reqData, bucketID)
}

// applyUpstreamAuthHeader 根据配置决定透传客户端鉴权头或替换为配置组上游密钥。
// 传参：dst 为上游请求头，src 为客户端原始请求头，group 为当前配置组。
func applyUpstreamAuthHeader(dst http.Header, src http.Header, group *config.ConfigGroup) {
	if dst == nil || group == nil {
		return
	}
	// 1. 透传鉴权模式或未配置上游 APIKey 时，优先原样保留客户端凭据
	if group.PassthroughAuth || strings.TrimSpace(group.APIKey) == "" {
		if src != nil {
			if authVal := strings.TrimSpace(src.Get("Authorization")); authVal != "" {
				dst.Set("Authorization", authVal)
			}
			if apiKeyVal := strings.TrimSpace(src.Get("x-api-key")); apiKeyVal != "" {
				dst.Set("x-api-key", apiKeyVal)
			}
		}
		if dst.Get("Authorization") == "" && strings.TrimSpace(group.APIKey) != "" {
			dst.Set("Authorization", "Bearer "+strings.TrimSpace(group.APIKey))
		}
		return
	}

	// 2. 替换模式使用配置组内置 APIKey
	dst.Set("Authorization", "Bearer "+strings.TrimSpace(group.APIKey))
}

// preserveSessionHeaders 将客户端自带的会话相关请求头保留至上游请求。
// 传参：src 为客户端原始请求头，dst 为发往上游的请求头。
func preserveSessionHeaders(src http.Header, dst http.Header) {
	if src == nil || dst == nil {
		return
	}
	for _, key := range []string{"X-Opencode-Session", "X-Opencode-Client", "X-Session-Id"} {
		if val := strings.TrimSpace(src.Get(key)); val != "" {
			dst.Set(key, val)
		}
	}
}

// sanitizeHeadersForLog 生成脱敏后的请求头键值对，隐藏鉴权凭据明文。
// 传参：headers 为原始 HTTP 请求头。
// 返回：脱敏后的键值映射。
func sanitizeHeadersForLog(headers http.Header) map[string]string {
	out := make(map[string]string, len(headers))
	for k, vals := range headers {
		joined := strings.Join(vals, ", ")
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "X-Api-Key") {
			if strings.HasPrefix(strings.ToLower(joined), "bearer ") {
				out[k] = "Bearer " + maskSecret(strings.TrimSpace(joined[7:]))
			} else {
				out[k] = maskSecret(joined)
			}
			continue
		}
		out[k] = joined
	}
	return out
}

// applySystemPromptOverrides 捕获请求中的系统提示词并在命中规则时应用覆盖。
// 传参：requestID 为链路标识，reqData 为可修改的请求体对象。
func (t *UpstreamTransport) applySystemPromptOverrides(requestID string, reqData map[string]interface{}) {
	messages, ok := reqData["messages"].([]interface{})
	if !ok {
		return
	}

	var entries []PromptEntry
	indexedHashes := make(map[int]string)

	// 1. 扫描所有 system 与 developer 角色消息并计算内容哈希
	for i, msg := range messages {
		msgMap, ok := msg.(map[string]interface{})
		if !ok {
			continue
		}
		role, _ := msgMap["role"].(string)
		if role != "system" && role != "developer" {
			continue
		}
		text := extractSystemPromptText(msgMap["content"])
		if text == "" {
			continue
		}
		h := t.promptSt.ComputeHash(text)
		indexedHashes[i] = h
		entries = append(entries, PromptEntry{Hash: h, Text: text})
	}

	if len(entries) == 0 {
		return
	}

	// 2. 收录新提示词并查询已配置的覆盖内容
	added, overrides := t.promptSt.CaptureAndGetOverrides(entries)
	for _, h := range added {
		t.logger.Printf("【代理转发】【收录系统提示词】[%s] hash=%s", requestID, h[:12])
	}

	if len(overrides) == 0 {
		return
	}

	// 3. 逐条替换或清空命中的系统提示词
	var newMessages []interface{}
	changed := false
	for i, msg := range messages {
		h, hasHash := indexedHashes[i]
		if !hasHash {
			newMessages = append(newMessages, msg)
			continue
		}
		override, hasOverride := overrides[h]
		if !hasOverride {
			newMessages = append(newMessages, msg)
			continue
		}
		changed = true
		if override == "" {
			t.logger.Printf("【代理转发】【清空系统提示词】[%s] hash=%s", requestID, h[:12])
			continue
		}
		msgMap, _ := msg.(map[string]interface{})
		replaced := make(map[string]interface{}, len(msgMap))
		for k, v := range msgMap {
			replaced[k] = v
		}
		replaced["content"] = override
		newMessages = append(newMessages, replaced)
		t.logger.Printf("【代理转发】【应用系统提示词覆盖】[%s] hash=%s", requestID, h[:12])
	}

	if changed {
		reqData["messages"] = newMessages
	}
}

// extractSystemPromptText 从字符串或分片数组格式的 content 中提取纯文本内容。
// 传参：content 为消息的 content 字段值。
// 返回：整理后的系统提示词纯文本。
func extractSystemPromptText(content interface{}) string {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []interface{}:
		var parts []string
		for _, item := range v {
			switch iv := item.(type) {
			case string:
				if t := strings.TrimSpace(iv); t != "" {
					parts = append(parts, t)
				}
			case map[string]interface{}:
				if text, ok := iv["text"].(string); ok {
					if t := strings.TrimSpace(text); t != "" {
						parts = append(parts, t)
					}
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

// StreamSSE 将上游 SSE 事件流逐行透传至客户端响应流。
// 传参：resp 为上游响应对象，w 为客户端响应写入器，done 为完成通知通道。
func StreamSSE(resp *http.Response, w http.ResponseWriter, done chan struct{}) {
	defer resp.Body.Close()
	defer close(done)

	flusher, canFlush := w.(http.Flusher)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()

		if _, err := w.Write(line); err != nil {
			return
		}
		if _, err := w.Write([]byte("\n")); err != nil {
			return
		}

		if len(line) == 0 {
			if canFlush {
				flusher.Flush()
			}
			continue
		}

		if canFlush {
			flusher.Flush()
		}

		if bytes.Equal(line, []byte("data: [DONE]")) {
			return
		}
	}
}

// StreamNonStreamAsSSE 将上游非流式 JSON 响应包装为 OpenAI SSE 数据块返回给客户端。
// 传参：respBody 为非流式响应字节，w 为客户端响应写入器，logger 为日志输出器。
func StreamNonStreamAsSSE(respBody []byte, w http.ResponseWriter, logger *log.Logger) {
	var respData map[string]interface{}
	if err := json.Unmarshal(respBody, &respData); err != nil {
		logger.Printf("【代理转发】【SSE转换失败】解析非流式响应失败: %v", err)
		w.Write(respBody)
		return
	}

	modelName, _ := respData["model"].(string)

	id, _ := respData["id"].(string)
	if id == "" {
		id = fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	}

	choices, _ := respData["choices"].([]interface{})
	if len(choices) == 0 {
		w.Write(respBody)
		return
	}

	flusher, canFlush := w.(http.Flusher)

	for i, choice := range choices {
		choiceMap, ok := choice.(map[string]interface{})
		if !ok {
			continue
		}

		finishReason := "stop"
		if fr, ok := choiceMap["finish_reason"].(string); ok && fr != "" {
			finishReason = fr
		}

		msg, _ := choiceMap["message"].(map[string]interface{})
		content, _ := msg["content"].(string)

		contentChunk := map[string]interface{}{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   modelName,
			"choices": []interface{}{
				map[string]interface{}{
					"index": i,
					"delta": map[string]interface{}{
						"role":    "assistant",
						"content": content,
					},
					"finish_reason": nil,
				},
			},
		}
		chunkJSON, _ := json.Marshal(contentChunk)
		w.Write([]byte("data: "))
		w.Write(chunkJSON)
		w.Write([]byte("\n\n"))

		finishChunk := map[string]interface{}{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   modelName,
			"choices": []interface{}{
				map[string]interface{}{
					"index":         i,
					"delta":         map[string]interface{}{},
					"finish_reason": finishReason,
				},
			},
		}
		finishJSON, _ := json.Marshal(finishChunk)
		w.Write([]byte("data: "))
		w.Write(finishJSON)
		w.Write([]byte("\n\n"))

		if canFlush {
			flusher.Flush()
		}
	}

	w.Write([]byte("data: [DONE]\n\n"))
	if canFlush {
		flusher.Flush()
	}
}

// ReadBody 读取并关闭 HTTP 响应体全部内容。
// 传参：resp 为待读取的 HTTP 响应对象。
// 返回：响应体字节切片与可能发生的错误。
func ReadBody(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
