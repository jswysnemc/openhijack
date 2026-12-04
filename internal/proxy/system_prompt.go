package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"sync"
)

// PromptEntry 表示单条待捕获的系统提示词记录。
type PromptEntry struct {
	Hash string
	Text string
}

// PromptItem 表示返回给 Web 控制台展示的系统提示词详情。
type PromptItem struct {
	Hash        string `json:"hash"`
	Original    string `json:"original"`
	Override    string `json:"override"`
	HasOverride bool   `json:"has_override"`
}

// SystemPromptStore 管理代理运行期间捕获的系统提示词及其覆盖文本。
type SystemPromptStore struct {
	mu        sync.RWMutex
	prompts   map[string]string
	overrides map[string]string
}

// NewSystemPromptStore 初始化空的系统提示词存储实例。
// 返回：新创建的 SystemPromptStore 指针。
func NewSystemPromptStore() *SystemPromptStore {
	return &SystemPromptStore{
		prompts:   make(map[string]string),
		overrides: make(map[string]string),
	}
}

// ComputeHash 计算系统提示词文本的 SHA-256 十六进制摘要。
// 传参：text 为原始提示词文本。
// 返回：64 位十六进制哈希字符串。
func (s *SystemPromptStore) ComputeHash(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// Capture 收录尚未记录的系统提示词。
// 传参：hash 为提示词哈希，text 为提示词原文。
// 返回：首次收录返回 true，已存在返回 false。
func (s *SystemPromptStore) Capture(hash, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.prompts[hash]; exists {
		return false
	}
	s.prompts[hash] = text
	return true
}

// SetOverride 设置指定哈希对应的系统提示词覆盖内容，空字符串表示删除该提示词。
// 传参：hash 为提示词哈希，text 为覆盖后的文本。
func (s *SystemPromptStore) SetOverride(hash, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overrides[hash] = text
}

// DeleteOverride 取消指定哈希的系统提示词覆盖，恢复原始提示词。
// 传参：hash 为提示词哈希。
func (s *SystemPromptStore) DeleteOverride(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.overrides, hash)
}

// GetOverride 查询指定哈希对应的覆盖文本。
// 传参：hash 为提示词哈希。
// 返回：覆盖文本与是否存在标记。
func (s *SystemPromptStore) GetOverride(hash string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	text, ok := s.overrides[hash]
	return text, ok
}

// ListAll 列出所有已捕获或已配置覆盖的系统提示词条目，按哈希稳定排序。
// 返回：PromptItem 切片。
func (s *SystemPromptStore) ListAll() []PromptItem {
	s.mu.RLock()
	defer s.mu.RUnlock()

	seen := make(map[string]struct{}, len(s.prompts)+len(s.overrides))
	items := make([]PromptItem, 0, len(s.prompts)+len(s.overrides))

	for h, original := range s.prompts {
		seen[h] = struct{}{}
		ov, hasOv := s.overrides[h]
		items = append(items, PromptItem{
			Hash:        h,
			Original:    original,
			Override:    ov,
			HasOverride: hasOv,
		})
	}
	for h, ov := range s.overrides {
		if _, ok := seen[h]; ok {
			continue
		}
		items = append(items, PromptItem{
			Hash:        h,
			Original:    "",
			Override:    ov,
			HasOverride: true,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].Hash < items[j].Hash
	})
	return items
}

// CaptureAndGetOverrides 批量收录提示词并返回当前已命中的覆盖映射。
// 传参：entries 为本次请求提取的提示词条目切片。
// 返回：新增收录的哈希列表以及生效的覆盖映射。
func (s *SystemPromptStore) CaptureAndGetOverrides(entries []PromptEntry) ([]string, map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var added []string
	for _, e := range entries {
		if _, exists := s.prompts[e.Hash]; !exists {
			s.prompts[e.Hash] = e.Text
			added = append(added, e.Hash)
		}
	}

	active := make(map[string]string)
	for k, v := range s.overrides {
		if _, exists := s.prompts[k]; exists {
			active[k] = v
		}
	}
	return added, active
}
