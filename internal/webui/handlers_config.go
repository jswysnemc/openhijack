package webui

import (
	"encoding/json"
	"fmt"
	"net/http"

	"openhijack/internal/config"
)

// PresetTemplate 描述可在控制台一键套用的上游与请求覆写模板。
type PresetTemplate struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Category        string                 `json:"category"`
	Description     string                 `json:"description"`
	TransparentMode bool                   `json:"transparent_mode,omitempty"`
	RecommendedURL  string                 `json:"recommended_url,omitempty"`
	MiddleRoute     string                 `json:"middle_route,omitempty"`
	HeaderOverrides map[string]string      `json:"header_overrides,omitempty"`
	BodyOverrides   map[string]interface{} `json:"body_overrides,omitempty"`
	DeleteFields    []string               `json:"delete_fields,omitempty"`
}

// handleConfig 处理配置的读取（GET）与保存热重载（PUT）。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.loadCurrentConfig()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("读取配置失败: %v", err))
			return
		}
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":          true,
			"config_path": s.configPath,
			"config":      cfg,
		})
	case http.MethodPut:
		// 1. 解析客户端提交的配置对象
		var req struct {
			Config config.Config `json:"config"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("配置 JSON 解析失败: %v", err))
			return
		}

		// 2. 校验并持久化保存到 TOML 文件
		if err := config.Save(s.configPath, &req.Config); err != nil {
			writeAPIError(w, http.StatusBadRequest, fmt.Sprintf("保存配置失败: %v", err))
			return
		}

		// 3. 重新读取规范化结果并同步热重载运行中的代理
		savedCfg, err := config.Load(s.configPath)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("重读已保存配置失败: %v", err))
			return
		}

		reloaded := false
		if s.proxyServer != nil {
			if err := s.proxyServer.ReloadConfig(savedCfg); err != nil {
				writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("配置已保存，但热重载代理失败: %v", err))
				return
			}
			reloaded = true
		}

		s.logger.Printf("【Web控制台】【保存配置】path=%s groups=%d active=%d reloaded=%v", s.configPath, len(savedCfg.ConfigGroups), savedCfg.CurrentConfigIndex, reloaded)
		writeAPIJSON(w, http.StatusOK, map[string]interface{}{
			"ok":       true,
			"reloaded": reloaded,
			"config":   savedCfg,
		})
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 GET 与 PUT 请求")
	}
}

// handleActivateGroup 快速切换当前激活的配置组并持久化保存。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handleActivateGroup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}

	// 1. 解析目标索引
	var req struct {
		Index int `json:"index"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "请求 JSON 格式错误")
		return
	}

	// 2. 加载配置并验证索引范围
	cfg, err := s.loadCurrentConfig()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("读取配置失败: %v", err))
		return
	}
	if req.Index < 0 || req.Index >= len(cfg.ConfigGroups) {
		writeAPIError(w, http.StatusBadRequest, "配置组索引超出范围")
		return
	}

	// 3. 更新索引、保存配置并热重载代理
	cfg.CurrentConfigIndex = req.Index
	if err := config.Save(s.configPath, cfg); err != nil {
		writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("保存配置失败: %v", err))
		return
	}
	if s.proxyServer != nil {
		if err := s.proxyServer.ReloadConfig(cfg); err != nil {
			writeAPIError(w, http.StatusInternalServerError, fmt.Sprintf("热重载代理失败: %v", err))
			return
		}
	}

	s.logger.Printf("【Web控制台】【切换配置组】index=%d name=%s", req.Index, cfg.CurrentGroup().Name)
	writeAPIJSON(w, http.StatusOK, map[string]interface{}{
		"ok":     true,
		"config": cfg,
	})
}

// handlePresets 返回内置常用上游与请求体/请求头覆写预设模板。
// 传参：w 为响应写入器，r 为 HTTP 请求对象。
func (s *Server) handlePresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "仅支持 GET 请求")
		return
	}

	presets := []PresetTemplate{
		{
			ID:              "opencode-go",
			Name:            "OpenCode Go 订阅直连",
			Category:        "透明模式推荐",
			Description:     "自动开启透明模式（不改模型、透传密钥），补齐 OpenCode Go 必填的 x-opencode-session 与 User-Agent 请求头，并注入 stream_options.include_usage 与 prompt_cache_key。",
			TransparentMode: true,
			RecommendedURL:  "https://opencode.ai/inference/go/openai",
			MiddleRoute:     "/v1",
			HeaderOverrides: map[string]string{
				"x-opencode-session": "{{session_id}}",
				"x-opencode-client":  "openhijack-agent",
				"User-Agent":         "openhijack-coding-agent/1.0",
			},
			BodyOverrides: map[string]interface{}{
				"prompt_cache_key": "{{session_id}}",
				"stream_options": map[string]interface{}{
					"include_usage": true,
				},
			},
		},
		{
			ID:          "stream-usage",
			Name:        "流式响应附带 Token 用量",
			Category:    "请求体扩展",
			Description: "为 OpenAI 兼容流式请求补充 stream_options.include_usage，解决部分客户端无法统计流式消耗的问题。",
			BodyOverrides: map[string]interface{}{
				"stream_options": map[string]interface{}{
					"include_usage": true,
				},
			},
		},
		{
			ID:          "reasoning-effort-high",
			Name:        "推理强度覆写 (high)",
			Category:    "模型参数",
			Description: "统一注入 reasoning_effort=high 并移除易冲突的 temperature 采样参数，适配推理模型接口。",
			BodyOverrides: map[string]interface{}{
				"reasoning_effort": "high",
			},
			DeleteFields: []string{"temperature"},
		},
		{
			ID:          "prompt-cache-24h",
			Name:        "长时提示词缓存键",
			Category:    "缓存优化",
			Description: "为多轮对话注入基于会话推导的 prompt_cache_key 与 24h 缓存保留期，提高上游提示词缓存命中率。",
			BodyOverrides: map[string]interface{}{
				"prompt_cache_key":       "{{session_id}}",
				"prompt_cache_retention": "24h",
			},
		},
	}

	writeAPIJSON(w, http.StatusOK, map[string]interface{}{
		"ok":      true,
		"presets": presets,
	})
}

// loadCurrentConfig 获取当前有效配置（优先从运行中的代理内存读取，否则直接读取磁盘文件）。
// 返回：配置对象指针与可能发生的错误。
func (s *Server) loadCurrentConfig() (*config.Config, error) {
	if s.proxyServer != nil {
		return s.proxyServer.CurrentConfig(), nil
	}
	return config.Load(s.configPath)
}
