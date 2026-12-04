package proxy

import (
	"sync"
	"time"
)

const defaultMaxRequestLogs = 100

// RequestLogEntry 记录单次代理转发的关键元数据与脱敏后的请求快照。
type RequestLogEntry struct {
	ID              string            `json:"id"`
	Timestamp       string            `json:"timestamp"`
	Method          string            `json:"method"`
	Path            string            `json:"path"`
	GroupName       string            `json:"group_name"`
	UpstreamURL     string            `json:"upstream_url"`
	Model           string            `json:"model"`
	Stream          bool              `json:"stream"`
	StatusCode      int               `json:"status_code"`
	DurationMs      int64             `json:"duration_ms"`
	Error           string            `json:"error,omitempty"`
	OverrideSummary OverrideSummary   `json:"override_summary"`
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	RequestBody     string            `json:"request_body,omitempty"`
}

// RequestRecorder 是固定容量的并发安全环形请求日志记录器。
type RequestRecorder struct {
	mu      sync.RWMutex
	entries []RequestLogEntry
	maxSize int
}

// NewRequestRecorder 创建指定最大保留条数的请求日志记录器。
// 传参：maxSize 为最大保留条数，传入小于等于 0 时使用默认值 100。
// 返回：初始化后的 RequestRecorder 指针。
func NewRequestRecorder(maxSize int) *RequestRecorder {
	if maxSize <= 0 {
		maxSize = defaultMaxRequestLogs
	}
	return &RequestRecorder{
		entries: make([]RequestLogEntry, 0, maxSize),
		maxSize: maxSize,
	}
}

// Add 追加一条请求日志，超出容量时自动淘汰最早的记录。
// 传参：entry 为单次请求日志条目。
func (r *RequestRecorder) Add(entry RequestLogEntry) {
	if r == nil {
		return
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().Format(time.RFC3339)
	}
	// 1. 截断过长请求体预览，避免内存膨胀
	const maxPreviewLen = 12 * 1024
	if len(entry.RequestBody) > maxPreviewLen {
		entry.RequestBody = entry.RequestBody[:maxPreviewLen] + "\n... (已截断)"
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.entries) >= r.maxSize {
		copy(r.entries, r.entries[1:])
		r.entries[len(r.entries)-1] = entry
		return
	}
	r.entries = append(r.entries, entry)
}

// List 按时间倒序返回当前记录的所有请求日志副本。
// 返回：最新在前的 RequestLogEntry 切片。
func (r *RequestRecorder) List() []RequestLogEntry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]RequestLogEntry, len(r.entries))
	for i := range r.entries {
		result[i] = r.entries[len(r.entries)-1-i]
	}
	return result
}

// Clear 清空所有已记录的请求日志。
func (r *RequestRecorder) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = r.entries[:0]
}
