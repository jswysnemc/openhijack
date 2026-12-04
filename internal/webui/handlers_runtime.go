package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"openhijack/internal/config"
	"openhijack/internal/proxy"
)

// handleStatus 返回当前 Web 服务与代理服务器的运行状态。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 GET 请求")
		return
	}

	// 1. 若绑定了运行中的代理实例，直接返回实时运行状态
	if s.proxyServer != nil {
		status := s.proxyServer.RuntimeStatus()
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":          true,
			"mode":        "serve",
			"web_addr":    s.Addr(),
			"config_path": s.configPath,
			"proxy":       status,
		})
		return
	}

	// 2. 独立 Web 模式仅加载配置文件摘要
	cfg, err := config.Load(s.configPath)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("读取配置失败: %v", err))
		return
	}
	group := cfg.CurrentGroup()
	writeAPIJSON(w, http.StatusOK, map[string]interface{}{
		"ok":          true,
		"mode":        "standalone",
		"web_addr":    s.Addr(),
		"config_path": s.configPath,
		"proxy": proxy.RuntimeStatus{
			Running:              false,
			ConfigPath:           s.configPath,
			HijackHost:           cfg.EffectiveHijackHost(),
			ActiveGroup:          group.Name,
			MappedModelID:        cfg.MappedModelID,
			TargetModelID:        cfg.TargetModelID(),
			UpstreamURL:          group.FullAPIURL("chat/completions"),
			TransparentModel:     group.TransparentModel,
			PassthroughAuth:      group.PassthroughAuth,
			DisablePromptCapture: group.DisablePromptCapture,
			BodyOverrideOn:       !group.BodyOverrideDisabled && (len(group.BodyOverrides) > 0 || len(group.BodyDeleteFields) > 0),
			HeaderOverOn:         !group.HeaderOverrideDisabled && len(group.HeaderOverrides) > 0,
		},
	})
}

// handlePreviewOverride 执行客户端示例请求体的覆写模拟，便于可视化验证规则。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handlePreviewOverride(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}

	// 1. 解析待模拟的配置组与示例请求体
	var req struct {
		MappedModelID       string                 `json:"mapped_model_id"`
		PromptCacheBucketID string                 `json:"prompt_cache_bucket_id"`
		Group               config.ConfigGroup     `json:"group"`
		SampleBody          map[string]interface{} `json:"sample_body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("预览参数 JSON 解析失败: %v", err))
		return
	}
	if req.SampleBody == nil {
		req.SampleBody = map[string]interface{}{
			"model": req.MappedModelID,
			"messages": []interface{}{
				map[string]interface{}{"role": "user", "content": "Hello"},
			},
			"stream": true,
		}
	}

	// 2. 调用代理层的覆写引擎生成真实转发预览结果
	tempCfg := &config.Config{
		MappedModelID:       req.MappedModelID,
		PromptCacheBucketID: req.PromptCacheBucketID,
		ConfigGroups:        []config.ConfigGroup{req.Group},
	}
	preview := proxy.PreviewOverrides(tempCfg, &req.Group, req.SampleBody)

	writeAPIJSON(w, http.StatusOK, map[string]interface{}{
		"ok":      true,
		"preview": preview,
	})
}

// handlePrompts 管理系统提示词的列表查询、覆盖设置与恢复原值。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handlePrompts(w http.ResponseWriter, r *http.Request) {
	if s.proxyServer == nil {
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"available": false,
			"prompts":   []proxy.PromptItem{},
		})
		return
	}

	store := s.proxyServer.PromptStore()

	switch r.Method {
	case http.MethodGet:
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"available": true,
			"prompts":   store.ListAll(),
		})
	case http.MethodPut:
		var req struct {
			Hash     string `json:"hash"`
			Override string `json:"override"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAPIError(w, http.StatusBadRequest, "请求 JSON 解析失败")
			return
		}
		hash := strings.TrimSpace(req.Hash)
		if hash == "" {
			writeAPIError(w, http.StatusBadRequest, "提示词 hash 不能为空")
			return
		}
		store.SetOverride(hash, req.Override)
		s.logger.Printf("【Web控制台】【更新系统提示词覆盖】hash=%s", hash)
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":      true,
			"prompts": store.ListAll(),
		})
	case http.MethodDelete:
		hash := strings.TrimSpace(r.URL.Query().Get("hash"))
		if hash == "" {
			writeAPIError(w, http.StatusBadRequest, "缺少 hash 参数")
			return
		}
		store.DeleteOverride(hash)
		s.logger.Printf("【Web控制台】【移除系统提示词覆盖】hash=%s", hash)
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":      true,
			"prompts": store.ListAll(),
		})
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 GET、PUT、DELETE 请求")
	}
}

// handleRequests 返回或清空代理最近转发的请求记录。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handleRequests(w http.ResponseWriter, r *http.Request) {
	if s.proxyServer == nil {
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"available": false,
			"requests":  []proxy.RequestLogEntry{},
		})
		return
	}

	switch r.Method {
	case http.MethodGet:
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":        true,
			"available": true,
			"requests":  s.proxyServer.Recorder().List(),
		})
	case http.MethodDelete:
		s.proxyServer.Recorder().Clear()
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":       true,
			"requests": []proxy.RequestLogEntry{},
		})
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 GET 与 DELETE 请求")
	}
}
