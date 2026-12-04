package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	ProviderOpenAIChatCompletion = "openai_chat_completion"
	DefaultHijackHost            = "api.openai.com"
)

// ConfigGroup 表示单个上游服务商配置组及其请求覆写规则。
type ConfigGroup struct {
	Name                   string                 `toml:"name" json:"name"`
	Provider               string                 `toml:"provider" json:"provider"`
	APIURL                 string                 `toml:"api_url" json:"api_url"`
	ModelID                string                 `toml:"model_id" json:"model_id"`
	APIKey                 string                 `toml:"api_key" json:"api_key"`
	MiddleRoute            string                 `toml:"middle_route" json:"middle_route"`
	ModelDiscoveryStrategy string                 `toml:"model_discovery_strategy,omitempty" json:"model_discovery_strategy,omitempty"`
	PromptCacheEnabled     bool                   `toml:"prompt_cache_enabled,omitempty" json:"prompt_cache_enabled"`
	TransparentModel       bool                   `toml:"transparent_model,omitempty" json:"transparent_model"`
	PassthroughAuth        bool                   `toml:"passthrough_auth,omitempty" json:"passthrough_auth"`
	DisablePromptCapture   bool                   `toml:"disable_prompt_capture,omitempty" json:"disable_prompt_capture"`
	BodyOverrideDisabled   bool                   `toml:"body_override_disabled,omitempty" json:"body_override_disabled"`
	BodyOverrides          map[string]interface{} `toml:"body_overrides,omitempty" json:"body_overrides"`
	BodyDeleteFields       []string               `toml:"body_delete_fields,omitempty" json:"body_delete_fields"`
	HeaderOverrideDisabled bool                   `toml:"header_override_disabled,omitempty" json:"header_override_disabled"`
	HeaderOverrides        map[string]string      `toml:"header_overrides,omitempty" json:"header_overrides"`
}

// Config 表示 OpenHijack 的完整配置结构。
type Config struct {
	HijackHost          string        `toml:"hijack_host,omitempty" json:"hijack_host"`
	MappedModelID       string        `toml:"mapped_model_id" json:"mapped_model_id"`
	AuthKey             string        `toml:"auth_key" json:"auth_key"`
	CurrentConfigIndex  int           `toml:"current_config_index" json:"current_config_index"`
	ConfigGroups        []ConfigGroup `toml:"config_groups" json:"config_groups"`
	PromptCacheBucketID string        `toml:"prompt_cache_bucket_id,omitempty" json:"prompt_cache_bucket_id,omitempty"`
}

// Load 从指定路径读取并校验 TOML 配置文件。
// 传参：path 为配置文件绝对或相对路径。
// 返回：校验规范化后的配置对象指针与可能发生的错误。
func Load(path string) (*Config, error) {
	// 1. 读取配置文件原始字节
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}

	// 2. 反序列化 TOML 到结构体
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}

	// 3. 执行配置规范化与字段校验
	if err := NormalizeAndValidate(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// NormalizeAndValidate 对配置结构执行默认值填充、规范化与合法性校验。
// 传参：cfg 为待校验的配置指针。
// 返回：校验失败时返回具体错误，成功返回 nil。
func NormalizeAndValidate(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("配置不能为空")
	}

	// 1. 规范化本地劫持域名（允许输入完整 URL，自动提取纯主机名）
	cfg.HijackHost = NormalizeHijackHost(cfg.HijackHost)

	// 2. 校验至少包含一个上游配置组
	if len(cfg.ConfigGroups) == 0 {
		return fmt.Errorf("配置文件中没有 config_groups")
	}

	// 2. 修正越界的当前激活索引
	if cfg.CurrentConfigIndex < 0 || cfg.CurrentConfigIndex >= len(cfg.ConfigGroups) {
		cfg.CurrentConfigIndex = 0
	}

	// 3. 逐个规范化并校验每个配置组
	for i := range cfg.ConfigGroups {
		if err := normalizeConfigGroup(&cfg.ConfigGroups[i]); err != nil {
			return fmt.Errorf("校验 config_groups[%d] 失败: %w", i, err)
		}
	}

	return nil
}

// normalizeConfigGroup 规范化并校验单个上游配置组。
// 传参：g 为待处理的配置组指针。
// 返回：校验错误，成功返回 nil。
func normalizeConfigGroup(g *ConfigGroup) error {
	// 1. 规范化服务商类型
	provider, err := normalizeProvider(g.Provider)
	if err != nil {
		return err
	}
	g.Provider = provider
	g.Name = strings.TrimSpace(g.Name)
	g.APIURL = strings.TrimSpace(g.APIURL)
	g.ModelID = strings.TrimSpace(g.ModelID)
	g.MiddleRoute = strings.TrimRight(strings.TrimSpace(g.MiddleRoute), "/")

	// 2. 清理空的删除字段项与空白请求头键
	if len(g.BodyDeleteFields) > 0 {
		cleaned := make([]string, 0, len(g.BodyDeleteFields))
		for _, f := range g.BodyDeleteFields {
			trimmed := strings.TrimSpace(f)
			if trimmed != "" {
				cleaned = append(cleaned, trimmed)
			}
		}
		g.BodyDeleteFields = cleaned
	}

	if len(g.HeaderOverrides) > 0 {
		cleanedHeaders := make(map[string]string, len(g.HeaderOverrides))
		for k, v := range g.HeaderOverrides {
			trimmedKey := strings.TrimSpace(k)
			if trimmedKey != "" {
				cleanedHeaders[trimmedKey] = v
			}
		}
		g.HeaderOverrides = cleanedHeaders
	}

	// 3. 校验服务商是否已受支持
	return validateConfigGroup(g)
}

// normalizeProvider 将 provider 别名转换为内部标准名称。
// 传参：provider 为用户配置的服务商名称。
// 返回：标准服务商名称与错误。
func normalizeProvider(provider string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", ProviderOpenAIChatCompletion, "openai":
		return ProviderOpenAIChatCompletion, nil
	case "openai_response":
		return "openai_response", nil
	case "anthropic":
		return "anthropic", nil
	case "gemini":
		return "gemini", nil
	default:
		return "", fmt.Errorf("不支持的 provider: %q", provider)
	}
}

// validateConfigGroup 校验配置组的服务商类型是否已实现。
// 传参：g 为配置组指针。
// 返回：未实现或不支持的服务商错误。
func validateConfigGroup(g *ConfigGroup) error {
	switch g.Provider {
	case ProviderOpenAIChatCompletion:
		return nil
	case "openai_response", "anthropic", "gemini":
		return fmt.Errorf("provider %q 尚未实现，目前仅支持 %q", g.Provider, ProviderOpenAIChatCompletion)
	default:
		return fmt.Errorf("不支持的 provider: %q", g.Provider)
	}
}

// Clone 深拷贝当前配置对象，避免并发读写引发数据竞争。
// 返回：完全独立的配置副本指针。
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil
	}
	var cloned Config
	if err := json.Unmarshal(raw, &cloned); err != nil {
		return nil
	}
	return &cloned
}

// NormalizeHijackHost 规范化本地 hosts 与证书劫持域名，支持输入完整 URL 并自动提取主机名。
// 传参：raw 为用户输入的域名或 URL 字符串。
// 返回：小写纯主机名，留空或无效时返回默认域名 api.openai.com。
func NormalizeHijackHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultHijackHost
	}

	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	if parsed, err := url.Parse(candidate); err == nil && parsed.Hostname() != "" {
		return strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	}

	cleaned := strings.TrimPrefix(strings.TrimPrefix(trimmed, "https://"), "http://")
	if idx := strings.IndexAny(cleaned, "/:?#"); idx >= 0 {
		cleaned = cleaned[:idx]
	}
	cleaned = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cleaned), "."))
	if cleaned == "" {
		return DefaultHijackHost
	}
	return cleaned
}

// EffectiveHijackHost 返回规范化后实际生效的本地劫持域名。
// 返回：域名字符串，例如 "api.openai.com"。
func (c *Config) EffectiveHijackHost() string {
	if c == nil {
		return DefaultHijackHost
	}
	return NormalizeHijackHost(c.HijackHost)
}

// CurrentGroup 返回当前激活的上游配置组指针。
// 返回：指向当前生效 ConfigGroup 的指针。
func (c *Config) CurrentGroup() *ConfigGroup {
	if c.CurrentConfigIndex >= 0 && c.CurrentConfigIndex < len(c.ConfigGroups) {
		return &c.ConfigGroups[c.CurrentConfigIndex]
	}
	return &c.ConfigGroups[0]
}

// TargetModelID 返回实际发往上游的模型 ID，未指定时回退到映射模型 ID。
// 返回：上游模型标识字符串。
func (c *Config) TargetModelID() string {
	g := c.CurrentGroup()
	if g.ModelID != "" {
		return g.ModelID
	}
	return c.MappedModelID
}

// TargetAPIBaseURL 返回去除末尾斜杠的上游基础地址。
// 返回：规范化后的基础 URL。
func (g *ConfigGroup) TargetAPIBaseURL() string {
	return strings.TrimRight(g.APIURL, "/")
}

// FullAPIURL 拼接上游基础地址、中间路由与端点后缀。
// 传参：suffix 为接口路径后缀，例如 "chat/completions"。
// 返回：完整的上游请求 URL。
func (g *ConfigGroup) FullAPIURL(suffix string) string {
	base := g.TargetAPIBaseURL()
	middle := g.MiddleRoute
	if middle != "" && middle != "/" {
		base = base + middle
	}
	return base + "/" + strings.TrimPrefix(suffix, "/")
}
