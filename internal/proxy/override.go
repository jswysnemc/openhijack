package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"openhijack/internal/config"
)

// OverrideSummary 记录一次转发请求实际应用的覆写统计结果。
type OverrideSummary struct {
	BodyModified   bool     `json:"body_modified"`
	DeletedFields  []string `json:"deleted_fields,omitempty"`
	MergedKeys     []string `json:"merged_keys,omitempty"`
	AppliedHeaders []string `json:"applied_headers,omitempty"`
}

// OverridePreviewResult 表示前端模拟覆写预览的返回结构。
type OverridePreviewResult struct {
	Body    map[string]interface{} `json:"body"`
	Headers map[string]string      `json:"headers"`
	Summary OverrideSummary        `json:"summary"`
}

// ApplyBodyOverrides 根据配置组规则对请求体执行字段删除与深度合并覆写。
// 传参：reqData 为原始请求体 JSON 对象，group 为当前激活的配置组。
// 返回：覆写摘要信息，标明是否发生变更及受影响字段。
func ApplyBodyOverrides(reqData map[string]interface{}, group *config.ConfigGroup) OverrideSummary {
	var summary OverrideSummary
	if reqData == nil || group == nil || group.BodyOverrideDisabled {
		return summary
	}

	// 1. 先按点分路径删除指定字段
	for _, fieldPath := range group.BodyDeleteFields {
		if deleteNestedField(reqData, fieldPath) {
			summary.BodyModified = true
			summary.DeletedFields = append(summary.DeletedFields, fieldPath)
		}
	}

	// 2. 再递归深度合并覆写对象
	if len(group.BodyOverrides) > 0 {
		for k, v := range group.BodyOverrides {
			summary.MergedKeys = append(summary.MergedKeys, k)
			mergeValueIntoMap(reqData, k, cloneInterfaceValue(v))
			summary.BodyModified = true
		}
	}

	return summary
}

// ApplyHeaderOverrides 根据配置组规则向上游 HTTP 请求注入或覆盖自定义请求头。
// 传参：headers 为目标 HTTP 请求头集合，group 为当前配置组，sessionID 为当前会话推导 ID。
// 返回：实际写入的请求头名称列表。
func ApplyHeaderOverrides(headers http.Header, group *config.ConfigGroup, sessionID string) []string {
	if headers == nil || group == nil || group.HeaderOverrideDisabled || len(group.HeaderOverrides) == 0 {
		return nil
	}

	applied := make([]string, 0, len(group.HeaderOverrides))
	for k, rawVal := range group.HeaderOverrides {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		// 1. 替换受支持的动态占位符
		resolvedVal := resolveOverrideTemplate(rawVal, sessionID)
		// 2. 写入请求头，允许自定义覆盖 User-Agent 等默认值
		headers.Set(key, resolvedVal)
		applied = append(applied, key)
	}
	return applied
}

// DeriveStableSessionID 基于请求体消息首段或配置桶生成稳定的会话标识，用于 {{session_id}} 占位符。
// 传参：reqData 为请求体对象，bucketID 为可选全局桶 ID。
// 返回：前缀为 "ses_" 的 24 位十六进制稳定会话标识。
func DeriveStableSessionID(reqData map[string]interface{}, bucketID string) string {
	hasher := sha256.New()
	if strings.TrimSpace(bucketID) != "" {
		hasher.Write([]byte("bucket:" + strings.TrimSpace(bucketID) + "\n"))
	}

	// 1. 优先读取显式传入的 prompt_cache_key 或 user 字段
	if reqData != nil {
		if key, ok := reqData["prompt_cache_key"].(string); ok && strings.TrimSpace(key) != "" {
			hasher.Write([]byte("cache_key:" + strings.TrimSpace(key)))
			return "ses_" + hex.EncodeToString(hasher.Sum(nil))[:24]
		}
		if userStr, ok := reqData["user"].(string); ok && strings.TrimSpace(userStr) != "" {
			hasher.Write([]byte("user:" + strings.TrimSpace(userStr)))
			return "ses_" + hex.EncodeToString(hasher.Sum(nil))[:24]
		}

		// 2. 回退使用首条系统/用户消息内容，保证同一对话多轮稳定命中同一哈希
		if msgs, ok := reqData["messages"].([]interface{}); ok && len(msgs) > 0 {
			limit := len(msgs)
			if limit > 2 {
				limit = 2
			}
			for i := 0; i < limit; i++ {
				if raw, err := json.Marshal(msgs[i]); err == nil {
					hasher.Write(raw)
					hasher.Write([]byte("\n"))
				}
			}
			return "ses_" + hex.EncodeToString(hasher.Sum(nil))[:24]
		}
	}

	hasher.Write([]byte("openhijack-default-session"))
	return "ses_" + hex.EncodeToString(hasher.Sum(nil))[:24]
}

// PreviewOverrides 模拟代理转发时的模型映射、请求体覆写与请求头注入，供 Web 控制台预览。
// 传参：cfg 为完整配置，group 为目标配置组，sampleBody 为客户端原始请求体。
// 返回：覆写后的完整请求体、请求头和摘要信息。
func PreviewOverrides(cfg *config.Config, group *config.ConfigGroup, sampleBody map[string]interface{}) OverridePreviewResult {
	// 1. 深拷贝输入样本，避免修改调用方原始 map
	cloned := make(map[string]interface{}, len(sampleBody))
	for k, v := range sampleBody {
		cloned[k] = cloneInterfaceValue(v)
	}

	// 2. 仅在非透明模型模式下覆写 model 字段
	if group != nil && !group.TransparentModel {
		if strings.TrimSpace(group.ModelID) != "" {
			cloned["model"] = group.ModelID
		} else if cfg != nil && strings.TrimSpace(cfg.MappedModelID) != "" {
			cloned["model"] = cfg.MappedModelID
		}
	}

	// 3. 推导会话 ID 并解析请求体字符串中的占位符
	bucketID := ""
	if cfg != nil {
		bucketID = cfg.PromptCacheBucketID
	}
	sessionID := DeriveStableSessionID(cloned, bucketID)

	// 4. 应用请求体删除与深度合并覆写
	summary := ApplyBodyOverrides(cloned, group)
	resolvePlaceholdersInMap(cloned, sessionID)

	// 5. 组装上游基础请求头与自定义覆写头
	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	if group != nil && group.PassthroughAuth {
		headers.Set("Authorization", "Bearer <透传客户端原始密钥>")
	} else if group != nil && group.APIKey != "" {
		headers.Set("Authorization", "Bearer "+maskSecret(group.APIKey))
	} else {
		headers.Set("Authorization", "Bearer <透传客户端原始密钥>")
	}
	if streamVal, ok := cloned["stream"]; ok && ToBool(streamVal) {
		headers.Set("Accept", "text/event-stream")
	}
	summary.AppliedHeaders = ApplyHeaderOverrides(headers, group, sessionID)

	flatHeaders := make(map[string]string, len(headers))
	for k, vals := range headers {
		flatHeaders[k] = strings.Join(vals, ", ")
	}

	return OverridePreviewResult{
		Body:    cloned,
		Headers: flatHeaders,
		Summary: summary,
	}
}

// resolveOverrideTemplate 替换覆写值中的动态模板变量。
// 传参：val 为原始字符串值，sessionID 为当前会话 ID。
// 返回：替换完成后的字符串。
func resolveOverrideTemplate(val string, sessionID string) string {
	if !strings.Contains(val, "{{") {
		return val
	}
	return strings.ReplaceAll(val, "{{session_id}}", sessionID)
}

// ResolvePlaceholdersInMap 递归替换请求体对象中所有字符串值里的模板变量。
// 传参：target 为请求体 map，sessionID 为当前会话 ID。
func ResolvePlaceholdersInMap(target map[string]interface{}, sessionID string) {
	resolvePlaceholdersInMap(target, sessionID)
}

// MaskSecret 对密钥字符串进行脱敏，保留首尾少量字符供展示核对。
// 传参：secret 为原始密钥。
// 返回：脱敏后的展示文本。
func MaskSecret(secret string) string {
	return maskSecret(secret)
}

// resolvePlaceholdersInMap 递归替换请求体对象中所有字符串值里的模板变量。
// 传参：target 为请求体 map，sessionID 为当前会话 ID。
func resolvePlaceholdersInMap(target map[string]interface{}, sessionID string) {
	for k, v := range target {
		switch typed := v.(type) {
		case string:
			target[k] = resolveOverrideTemplate(typed, sessionID)
		case map[string]interface{}:
			resolvePlaceholdersInMap(typed, sessionID)
		case []interface{}:
			for i, item := range typed {
				if s, ok := item.(string); ok {
					typed[i] = resolveOverrideTemplate(s, sessionID)
				} else if m, ok := item.(map[string]interface{}); ok {
					resolvePlaceholdersInMap(m, sessionID)
				}
			}
		}
	}
}

// deleteNestedField 按点分路径（例如 "reasoning.effort"）从 map 中删除字段。
// 传参：target 为目标 JSON 对象，path 为点分字段路径。
// 返回：若字段存在并已删除则返回 true，否则返回 false。
func deleteNestedField(target map[string]interface{}, path string) bool {
	parts := strings.Split(strings.TrimSpace(path), ".")
	if len(parts) == 0 {
		return false
	}

	current := target
	for i := 0; i < len(parts)-1; i++ {
		next, ok := current[parts[i]].(map[string]interface{})
		if !ok {
			return false
		}
		current = next
	}

	lastKey := parts[len(parts)-1]
	if _, exists := current[lastKey]; !exists {
		return false
	}
	delete(current, lastKey)
	return true
}

// mergeValueIntoMap 将单个键值递归深度合并到目标 map 中。
// 传参：dst 为目标对象，key 为写入键名，val 为覆写值。
func mergeValueIntoMap(dst map[string]interface{}, key string, val interface{}) {
	valMap, isValMap := val.(map[string]interface{})
	if !isValMap {
		dst[key] = val
		return
	}

	existingMap, isExistingMap := dst[key].(map[string]interface{})
	if !isExistingMap || existingMap == nil {
		dst[key] = valMap
		return
	}

	for subKey, subVal := range valMap {
		mergeValueIntoMap(existingMap, subKey, subVal)
	}
}

// cloneInterfaceValue 深拷贝任意 JSON 兼容值，避免修改配置原对象。
// 传参：v 为待拷贝值。
// 返回：深拷贝后的值。
func cloneInterfaceValue(v interface{}) interface{} {
	switch typed := v.(type) {
	case map[string]interface{}:
		copied := make(map[string]interface{}, len(typed))
		for k, val := range typed {
			copied[k] = cloneInterfaceValue(val)
		}
		return copied
	case []interface{}:
		copied := make([]interface{}, len(typed))
		for i, val := range typed {
			copied[i] = cloneInterfaceValue(val)
		}
		return copied
	default:
		return v
	}
}

// maskSecret 对密钥字符串进行脱敏，保留首尾少量字符供核对。
// 传参：secret 为原始密钥。
// 返回：脱敏后的展示文本。
func maskSecret(secret string) string {
	trimmed := strings.TrimSpace(secret)
	if len(trimmed) <= 8 {
		return "****"
	}
	return fmt.Sprintf("%s****%s", trimmed[:4], trimmed[len(trimmed)-4:])
}
