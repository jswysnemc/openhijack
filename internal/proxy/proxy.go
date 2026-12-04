package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"openhijack/internal/config"
)

// RuntimeStatus 表示代理服务器当前运行状态摘要，供 Web 控制台展示。
type RuntimeStatus struct {
	Running              bool   `json:"running"`
	ListenAddr           string `json:"listen_addr"`
	UseTLS               bool   `json:"use_tls"`
	ConfigPath           string `json:"config_path"`
	HijackHost           string `json:"hijack_host"`
	ActiveGroup          string `json:"active_group"`
	MappedModelID        string `json:"mapped_model_id"`
	TargetModelID        string `json:"target_model_id"`
	UpstreamURL          string `json:"upstream_url"`
	DebugMode            bool   `json:"debug_mode"`
	ForceStream          bool   `json:"force_stream"`
	StartedAt            string `json:"started_at"`
	TransparentModel     bool   `json:"transparent_model"`
	PassthroughAuth      bool   `json:"passthrough_auth"`
	DisablePromptCapture bool   `json:"disable_prompt_capture"`
	BodyOverrideOn       bool   `json:"body_override_on"`
	HeaderOverOn         bool   `json:"header_override_on"`
}

// ProxyServer 提供本地 OpenAI 兼容 HTTPS/HTTP 代理与运行时配置热重载能力。
type ProxyServer struct {
	mu          sync.RWMutex
	configPath  string
	config      *config.Config
	auth        *ProxyAuth
	transport   *UpstreamTransport
	recorder    *RequestRecorder
	logger      *log.Logger
	server      *http.Server
	listenHost  string
	listenPort  int
	debugMode   bool
	forceStream bool
	useTLS      bool
	tlsCertFile string
	tlsKeyFile  string
	cleanupFn   func()
	startedAt   time.Time
	running     bool
}

const openAIDefaultRoutePrefix = "/v1"

// ServeOptions 封装代理服务器启动所需参数。
type ServeOptions struct {
	ConfigPath       string
	Host             string
	Port             int
	UseTLS           bool
	DebugMode        bool
	DisableSSLStrict bool
	ForceStream      bool
	StreamMode       string
	TLSCertFile      string
	TLSKeyFile       string
	CleanupFn        func()
}

// NewProxyServer 加载配置并创建本地代理服务器实例。
// 传参：opts 为代理启动选项。
// 返回：初始化后的 ProxyServer 指针与可能发生的错误。
func NewProxyServer(opts ServeOptions) (*ProxyServer, error) {
	// 1. 加载并校验配置文件
	cfg, err := config.Load(opts.ConfigPath)
	if err != nil {
		return nil, err
	}

	logger := log.New(os.Stderr, "[openhijack] ", log.LstdFlags|log.Lmicroseconds)
	group := cfg.CurrentGroup()
	logger.Printf("【代理服务】【初始化】配置加载成功: mapped_model_id=%s, 当前组=%s", cfg.MappedModelID, group.Name)
	logger.Printf("【代理服务】【初始化】上游配置: provider=%s, api_url=%s, model_id=%s", group.Provider, group.APIURL, group.ModelID)

	// 2. 初始化鉴权、上游转发器与请求记录器
	auth := NewProxyAuth(cfg.AuthKey)
	transport := NewUpstreamTransport(cfg, opts.DebugMode, opts.DisableSSLStrict, logger)
	transport.SetForceStream(opts.ForceStream)

	return &ProxyServer{
		configPath:  opts.ConfigPath,
		config:      cfg,
		auth:        auth,
		transport:   transport,
		recorder:    NewRequestRecorder(defaultMaxRequestLogs),
		logger:      logger,
		listenHost:  opts.Host,
		listenPort:  opts.Port,
		debugMode:   opts.DebugMode,
		forceStream: opts.ForceStream,
		useTLS:      opts.UseTLS,
		tlsCertFile: opts.TLSCertFile,
		tlsKeyFile:  opts.TLSKeyFile,
		cleanupFn:   opts.CleanupFn,
	}, nil
}

// ReloadConfig 校验并热更新代理服务器运行中的配置，立即对新请求生效。
// 传参：cfg 为新的配置对象指针。
// 返回：配置校验错误，成功返回 nil。
func (s *ProxyServer) ReloadConfig(cfg *config.Config) error {
	snapshot := cfg.Clone()
	if err := config.NormalizeAndValidate(snapshot); err != nil {
		return err
	}

	// 1. 并发安全替换运行时配置与鉴权密钥
	s.mu.Lock()
	s.config = snapshot
	s.auth = NewProxyAuth(snapshot.AuthKey)
	s.mu.Unlock()

	// 2. 同步刷新上游转发器配置
	s.transport.UpdateConfig(snapshot)

	group := snapshot.CurrentGroup()
	s.logger.Printf("【代理服务】【配置热重载】当前组=%s, mapped_model_id=%s -> %s, upstream=%s", group.Name, snapshot.MappedModelID, snapshot.TargetModelID(), group.FullAPIURL("chat/completions"))
	return nil
}

// CurrentConfig 返回当前生效配置的深拷贝副本。
// 返回：独立 Config 指针。
func (s *ProxyServer) CurrentConfig() *config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config.Clone()
}

// PromptStore 返回当前代理实例的系统提示词存储。
// 返回：SystemPromptStore 指针。
func (s *ProxyServer) PromptStore() *SystemPromptStore {
	return s.transport.PromptStore()
}

// Recorder 返回当前代理实例的最近请求记录器。
// 返回：RequestRecorder 指针。
func (s *ProxyServer) Recorder() *RequestRecorder {
	return s.recorder
}

// RuntimeStatus 汇总并返回当前代理服务的运行状态信息。
// 返回：RuntimeStatus 结构体。
func (s *ProxyServer) RuntimeStatus() RuntimeStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()

	group := s.config.CurrentGroup()
	started := ""
	if !s.startedAt.IsZero() {
		started = s.startedAt.Format(time.RFC3339)
	}
	return RuntimeStatus{
		Running:              s.running,
		ListenAddr:           fmt.Sprintf("%s:%d", s.listenHost, s.listenPort),
		UseTLS:               s.useTLS,
		ConfigPath:           s.configPath,
		HijackHost:           s.config.EffectiveHijackHost(),
		ActiveGroup:          group.Name,
		MappedModelID:        s.config.MappedModelID,
		TargetModelID:        s.config.TargetModelID(),
		UpstreamURL:          group.FullAPIURL("chat/completions"),
		DebugMode:            s.debugMode,
		ForceStream:          s.forceStream,
		StartedAt:            started,
		TransparentModel:     group.TransparentModel,
		PassthroughAuth:      group.PassthroughAuth,
		DisablePromptCapture: group.DisablePromptCapture,
		BodyOverrideOn:       !group.BodyOverrideDisabled && (len(group.BodyOverrides) > 0 || len(group.BodyDeleteFields) > 0),
		HeaderOverOn:         !group.HeaderOverrideDisabled && len(group.HeaderOverrides) > 0,
	}
}

// snapshotRuntime 读取单次请求所需的配置和鉴权实例快照。
// 返回：当前配置指针与鉴权器指针。
func (s *ProxyServer) snapshotRuntime() (*config.Config, *ProxyAuth) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config, s.auth
}

func (s *ProxyServer) newRequestID() string {
	return fmt.Sprintf("%06x", time.Now().UnixNano()%0xFFFFFF)
}

func (s *ProxyServer) timestampMs() string {
	now := time.Now()
	return now.Format("15:04:05") + fmt.Sprintf(".%03d", now.Nanosecond()/1000000)
}

func (s *ProxyServer) logRequest(requestID, message string) {
	s.logger.Printf("%s [%s] %s", s.timestampMs(), requestID, message)
}

func buildDefaultOpenAIRoute(suffix string) string {
	return openAIDefaultRoutePrefix + "/" + strings.TrimPrefix(suffix, "/")
}

func buildGroupRoute(group *config.ConfigGroup, suffix string) string {
	middle := group.MiddleRoute
	if middle == "" || middle == "/" {
		return "/" + strings.TrimPrefix(suffix, "/")
	}
	return strings.TrimRight(middle, "/") + "/" + strings.TrimPrefix(suffix, "/")
}

func routeVariantsForGroup(group *config.ConfigGroup, suffix string) []string {
	candidates := []string{
		buildGroupRoute(group, suffix),
		buildDefaultOpenAIRoute(suffix),
	}
	seen := make(map[string]struct{}, len(candidates))
	routes := make([]string, 0, len(candidates))
	for _, route := range candidates {
		if _, exists := seen[route]; exists {
			continue
		}
		seen[route] = struct{}{}
		routes = append(routes, route)
	}
	return routes
}

func matchesRoute(path string, candidates []string) bool {
	for _, c := range candidates {
		if path == c {
			return true
		}
	}
	return false
}

func (s *ProxyServer) authorizeRequest(w http.ResponseWriter, r *http.Request, cfg *config.Config, auth *ProxyAuth, requestID string, logScope string) bool {
	// 透传鉴权模式下跳过本地 auth_key 拦截，将客户端凭据直接交给上游校验
	if cfg != nil && cfg.CurrentGroup().PassthroughAuth {
		return true
	}
	if auth.Verify(r.Header.Get("Authorization")) {
		return true
	}

	s.logRequest(requestID, logScope+"鉴权失败")
	WriteAuthenticationError(w)
	return false
}

func (s *ProxyServer) handleModels(w http.ResponseWriter, r *http.Request) {
	cfg, auth := s.snapshotRuntime()
	// 透明模型模式下直接将模型列表请求透明透传至上游
	if cfg.CurrentGroup().TransparentModel {
		s.forwardPassthrough(w, r, cfg.CurrentGroup().FullAPIURL("models"))
		return
	}

	requestID := s.newRequestID()
	s.logRequest(requestID, fmt.Sprintf("收到模型列表请求 %s", r.URL.Path))

	if !s.authorizeRequest(w, r, cfg, auth, requestID, "模型列表请求") {
		return
	}

	modelData := map[string]interface{}{
		"object": "list",
		"data": []interface{}{
			map[string]interface{}{
				"id":       cfg.MappedModelID,
				"object":   "model",
				"owned_by": "openai",
				"created":  time.Now().Unix(),
				"permission": []interface{}{
					map[string]interface{}{
						"id":                   fmt.Sprintf("modelperm-%s", cfg.MappedModelID),
						"object":               "model_permission",
						"created":              time.Now().Unix(),
						"allow_create_engine":  false,
						"allow_sampling":       true,
						"allow_logprobs":       true,
						"allow_search_indices": false,
						"allow_view":           true,
						"allow_fine_tuning":    false,
						"organization":         "*",
						"group":                nil,
						"is_blocking":          false,
					},
				},
			},
		},
	}

	s.logRequest(requestID, fmt.Sprintf("返回映射模型: %s", cfg.MappedModelID))
	WriteJSON(w, http.StatusOK, modelData)
}

func (s *ProxyServer) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()
	cfg, auth := s.snapshotRuntime()
	requestID := s.newRequestID()

	s.logRequest(requestID, fmt.Sprintf("收到 Chat Completions 请求 %s", r.URL.Path))

	if r.Method != http.MethodPost {
		WriteJSON(w, http.StatusMethodNotAllowed, map[string]interface{}{
			"error": map[string]interface{}{
				"message": "Method not allowed",
				"type":    "invalid_request_error",
			},
		})
		return
	}

	// 1. 读取并解析原始 JSON 请求体
	body, err := ReadRequestBody(r)
	if err != nil {
		s.logRequest(requestID, fmt.Sprintf("读取请求体失败: %v", err))
		WriteJSON(w, http.StatusBadRequest, map[string]interface{}{
			"error": "Failed to read request body",
		})
		return
	}

	var reqData map[string]interface{}
	if err := json.Unmarshal(body, &reqData); err != nil {
		s.logRequest(requestID, "解析 JSON 失败或请求不是 JSON 格式")
		WriteJSON(w, http.StatusBadRequest, map[string]interface{}{
			"error":   "Invalid JSON or Content-Type",
			"message": "The request body must be valid JSON and the Content-Type header must be 'application/json'.",
		})
		return
	}

	if s.debugMode {
		headersStr := ""
		for k, v := range r.Header {
			headersStr += fmt.Sprintf("%s: %s\n", k, strings.Join(v, ", "))
		}
		s.logRequest(requestID, fmt.Sprintf("--- 请求头 (调试模式) ---\n%s---", headersStr))
		s.logRequest(requestID, fmt.Sprintf("--- 请求体 (调试模式) ---\n%s\n---", string(body)))
	}

	// 2. 校验客户端代理鉴权密钥
	if !s.authorizeRequest(w, r, cfg, auth, requestID, "Chat Completions 请求") {
		return
	}

	clientRequestedStream := false
	if streamVal, ok := reqData["stream"]; ok {
		clientRequestedStream = ToBool(streamVal)
	}
	s.logRequest(requestID, fmt.Sprintf("客户端请求的流模式: %v", clientRequestedStream))

	// 3. 转发至上游并应用请求体/请求头覆写
	upstreamResp, meta, err := s.transport.ForwardChatCompletionsWithMeta(r.Context(), requestID, body, clientRequestedStream, r.Header)
	if err != nil {
		s.logRequest(requestID, fmt.Sprintf("上游请求失败: %v", err))
		s.recorder.Add(RequestLogEntry{
			ID:              requestID,
			Method:          r.Method,
			Path:            r.URL.Path,
			GroupName:       meta.GroupName,
			UpstreamURL:     meta.UpstreamURL,
			Model:           meta.Model,
			Stream:          meta.Stream,
			StatusCode:      http.StatusBadGateway,
			DurationMs:      time.Since(startTime).Milliseconds(),
			Error:           err.Error(),
			OverrideSummary: meta.OverrideSummary,
			RequestHeaders:  meta.RequestHeaders,
			RequestBody:     meta.RequestBody,
		})
		WriteOpenAIError(w, http.StatusBadGateway, fmt.Sprintf("Upstream request failed: %v", err), "upstream_error")
		return
	}

	s.logRequest(requestID, fmt.Sprintf("上游响应状态: %d", upstreamResp.StatusCode))

	// 4. 记录本次转发元数据
	recordEntry := RequestLogEntry{
		ID:              requestID,
		Method:          r.Method,
		Path:            r.URL.Path,
		GroupName:       meta.GroupName,
		UpstreamURL:     meta.UpstreamURL,
		Model:           meta.Model,
		Stream:          meta.Stream,
		StatusCode:      upstreamResp.StatusCode,
		DurationMs:      time.Since(startTime).Milliseconds(),
		OverrideSummary: meta.OverrideSummary,
		RequestHeaders:  meta.RequestHeaders,
		RequestBody:     meta.RequestBody,
	}

	if upstreamResp.StatusCode != http.StatusOK {
		respBody, _ := ReadBody(upstreamResp)
		recordEntry.Error = string(respBody)
		recordEntry.DurationMs = time.Since(startTime).Milliseconds()
		s.recorder.Add(recordEntry)

		s.logRequest(requestID, fmt.Sprintf("上游错误响应: %s", string(respBody)))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(upstreamResp.StatusCode)
		w.Write(respBody)
		return
	}

	contentType := upstreamResp.Header.Get("Content-Type")
	isUpstreamStream := strings.Contains(contentType, "text/event-stream")

	if isUpstreamStream {
		s.logRequest(requestID, "返回流式响应")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		done := make(chan struct{})
		go func() {
			StreamSSE(upstreamResp, w, done)
		}()
		<-done
		recordEntry.DurationMs = time.Since(startTime).Milliseconds()
		s.recorder.Add(recordEntry)
		return
	}

	respBody, err := ReadBody(upstreamResp)
	if err != nil {
		recordEntry.StatusCode = http.StatusBadGateway
		recordEntry.Error = err.Error()
		recordEntry.DurationMs = time.Since(startTime).Milliseconds()
		s.recorder.Add(recordEntry)

		s.logRequest(requestID, fmt.Sprintf("读取上游响应失败: %v", err))
		WriteJSON(w, http.StatusBadGateway, map[string]interface{}{
			"error": "Failed to read upstream response",
		})
		return
	}

	recordEntry.DurationMs = time.Since(startTime).Milliseconds()
	s.recorder.Add(recordEntry)

	if clientRequestedStream {
		s.logRequest(requestID, "将非流式响应转换为 SSE 流返回给客户端")
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		StreamNonStreamAsSSE(respBody, w, s.logger)
		return
	}

	if s.debugMode {
		s.logRequest(requestID, fmt.Sprintf("--- 完整响应体 (调试模式) ---\n%s\n---", string(respBody)))
	} else {
		s.logRequest(requestID, "返回非流式 JSON 响应")
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(respBody)
}

func (s *ProxyServer) handleOther(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.snapshotRuntime()
	upstreamURL := cfg.CurrentGroup().TargetAPIBaseURL() + r.URL.Path
	s.forwardPassthrough(w, r, upstreamURL)
}

// forwardPassthrough 将任意 HTTP 请求透明转发到指定上游 URL，同时按配置执行鉴权透传与请求体/请求头覆写。
// 传参：w 为响应写入器，r 为原始请求，upstreamURL 为目标上游地址（不含查询串）。
func (s *ProxyServer) forwardPassthrough(w http.ResponseWriter, r *http.Request, upstreamURL string) {
	startTime := time.Now()
	cfg, auth := s.snapshotRuntime()
	group := cfg.CurrentGroup()
	requestID := s.newRequestID()
	s.logRequest(requestID, fmt.Sprintf("透传请求: %s %s", r.Method, r.URL.Path))

	if !s.authorizeRequest(w, r, cfg, auth, requestID, "透传请求") {
		return
	}

	if r.URL.RawQuery != "" {
		upstreamURL += "?" + r.URL.RawQuery
	}

	body, err := ReadRequestBody(r)
	if err != nil {
		WriteJSON(w, http.StatusBadRequest, map[string]interface{}{"error": "Failed to read request body"})
		return
	}

	// 1. 对 JSON 对象类型的透传请求同样支持请求体覆写
	var overrideSummary OverrideSummary
	var parsedBody map[string]interface{}
	if len(body) > 0 && strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		if err := json.Unmarshal(body, &parsedBody); err == nil && parsedBody != nil {
			sessionID := resolveRequestSessionID(r.Header, parsedBody, cfg.PromptCacheBucketID)
			overrideSummary = ApplyBodyOverrides(parsedBody, group)
			if overrideSummary.BodyModified {
				resolvePlaceholdersInMap(parsedBody, sessionID)
				if encoded, err := json.Marshal(parsedBody); err == nil {
					body = encoded
				}
			}
		}
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		WriteJSON(w, http.StatusInternalServerError, map[string]interface{}{"error": "Failed to create upstream request"})
		return
	}

	// 2. 复制除主机与长度控制头外的请求头，并按模式决定透传或替换鉴权头
	for k, v := range r.Header {
		if strings.EqualFold(k, "host") || strings.EqualFold(k, "content-length") || strings.EqualFold(k, "authorization") || strings.EqualFold(k, "x-api-key") {
			continue
		}
		req.Header[k] = v
	}
	applyUpstreamAuthHeader(req.Header, r.Header, group)
	sessionID := resolveRequestSessionID(r.Header, parsedBody, cfg.PromptCacheBucketID)
	overrideSummary.AppliedHeaders = ApplyHeaderOverrides(req.Header, group, sessionID)

	resp, err := s.transport.client.Do(req)
	if err != nil {
		s.logRequest(requestID, fmt.Sprintf("透传上游请求失败: %v", err))
		s.recorder.Add(RequestLogEntry{
			ID:              requestID,
			Method:          r.Method,
			Path:            r.URL.Path,
			GroupName:       group.Name,
			UpstreamURL:     upstreamURL,
			StatusCode:      http.StatusBadGateway,
			DurationMs:      time.Since(startTime).Milliseconds(),
			Error:           err.Error(),
			OverrideSummary: overrideSummary,
			RequestHeaders:  sanitizeHeadersForLog(req.Header),
			RequestBody:     string(body),
		})
		WriteJSON(w, http.StatusBadGateway, map[string]interface{}{"error": "Upstream request failed"})
		return
	}
	defer resp.Body.Close()

	s.recorder.Add(RequestLogEntry{
		ID:              requestID,
		Method:          r.Method,
		Path:            r.URL.Path,
		GroupName:       group.Name,
		UpstreamURL:     upstreamURL,
		StatusCode:      resp.StatusCode,
		DurationMs:      time.Since(startTime).Milliseconds(),
		OverrideSummary: overrideSummary,
		RequestHeaders:  sanitizeHeadersForLog(req.Header),
		RequestBody:     string(body),
	})

	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	readBuf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(readBuf)
		if n > 0 {
			w.Write(readBuf[:n])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if err != nil {
			break
		}
	}
}

// setupRoutes 创建动态路由分发器，支持热重载后实时匹配最新 middle_route。
// 返回：统一入口的 http.Handler。
func (s *ProxyServer) setupRoutes() http.Handler {
	cfg, _ := s.snapshotRuntime()
	group := cfg.CurrentGroup()
	s.logger.Printf("【代理服务】【路由注册】模型路由: GET %s", strings.Join(routeVariantsForGroup(group, "models"), ", "))
	s.logger.Printf("【代理服务】【路由注册】对话路由: POST %s", strings.Join(routeVariantsForGroup(group, "chat/completions"), ", "))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		currentCfg, _ := s.snapshotRuntime()
		currentGroup := currentCfg.CurrentGroup()

		if matchesRoute(r.URL.Path, routeVariantsForGroup(currentGroup, "models")) {
			if r.Method == http.MethodGet {
				s.handleModels(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}

		if matchesRoute(r.URL.Path, routeVariantsForGroup(currentGroup, "chat/completions")) {
			s.handleChatCompletions(w, r)
			return
		}

		s.handleOther(w, r)
	})
}

// Start 启动本地代理监听服务。
// 返回：监听失败时返回错误，成功返回 nil。
func (s *ProxyServer) Start() error {
	handler := s.setupRoutes()

	addr := fmt.Sprintf("%s:%d", s.listenHost, s.listenPort)

	s.server = &http.Server{
		Addr:    addr,
		Handler: handler,
		BaseContext: func(l net.Listener) context.Context {
			return context.Background()
		},
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", addr, err)
	}

	s.mu.Lock()
	s.running = true
	s.startedAt = time.Now()
	cfg := s.config
	s.mu.Unlock()

	if s.useTLS && s.tlsCertFile != "" && s.tlsKeyFile != "" {
		s.logger.Printf("【代理服务】【启动】监听 %s (HTTPS/TLS 模式)", addr)
		go func() {
			if err := s.server.ServeTLS(ln, s.tlsCertFile, s.tlsKeyFile); err != nil && err != http.ErrServerClosed {
				s.logger.Printf("【代理服务】【运行异常】服务器错误: %v", err)
			}
		}()
	} else {
		s.logger.Printf("【代理服务】【启动】监听 %s (HTTP 模式)", addr)
		go func() {
			if err := s.server.Serve(ln); err != nil && err != http.ErrServerClosed {
				s.logger.Printf("【代理服务】【运行异常】服务器错误: %v", err)
			}
		}()
	}

	s.logger.Printf("【代理服务】【就绪】模型映射: %s -> %s", cfg.MappedModelID, cfg.TargetModelID())
	s.logger.Printf("【代理服务】【就绪】上游地址: %s", cfg.CurrentGroup().FullAPIURL("chat/completions"))

	return nil
}

// Stop 优雅关闭代理监听服务。
// 返回：关闭过程中的错误。
func (s *ProxyServer) Stop() error {
	s.mu.Lock()
	s.running = false
	srv := s.server
	s.mu.Unlock()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
	return nil
}

// Wait 阻塞等待退出信号，执行优雅停机与清理回调。
func (s *ProxyServer) Wait() {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	sig := <-stop
	s.logger.Printf("【代理服务】【停止】收到信号 %v，正在关闭...", sig)
	s.Stop()
	if s.cleanupFn != nil {
		s.cleanupFn()
	}
}
