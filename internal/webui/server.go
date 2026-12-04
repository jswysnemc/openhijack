package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"openhijack/internal/proxy"
)

// Options 定义内嵌 Web 管理服务的启动参数。
type Options struct {
	ListenAddr  string
	ConfigPath  string
	ProxyServer *proxy.ProxyServer
	Logger      *log.Logger
}

// Server 提供内嵌前端页面与配置管理 REST API 的本地 HTTP 服务。
type Server struct {
	mu          sync.Mutex
	listenAddr  string
	actualAddr  string
	configPath  string
	proxyServer *proxy.ProxyServer
	logger      *log.Logger
	httpServer  *http.Server
}

// NewServer 创建内嵌 Web 管理服务实例。
// 传参：opts 为 Web 服务启动配置。
// 返回：初始化完成的 Server 指针。
func NewServer(opts Options) *Server {
	addr := strings.TrimSpace(opts.ListenAddr)
	if addr == "" {
		addr = "127.0.0.1:18080"
	}
	logger := opts.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "[openhijack-web] ", log.LstdFlags|log.Lmicroseconds)
	}
	return &Server{
		listenAddr:  addr,
		configPath:  opts.ConfigPath,
		proxyServer: opts.ProxyServer,
		logger:      logger,
	}
}

// Handler 构建 Web 管理服务的完整路由处理器（API 路由 + 内嵌静态文件服务）。
// 返回：可用于启动服务或单元测试的 http.Handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// 1. 注册配置与预设管理接口
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/config/activate", s.handleActivateGroup)
	mux.HandleFunc("/api/presets", s.handlePresets)

	// 2. 注册运行时状态、覆写预览、上游探测、系统提示词与请求日志接口
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/preview-override", s.handlePreviewOverride)
	mux.HandleFunc("/api/upstream/models", s.handleUpstreamModels)
	mux.HandleFunc("/api/upstream/test", s.handleUpstreamTest)
	mux.HandleFunc("/api/prompts", s.handlePrompts)
	mux.HandleFunc("/api/requests", s.handleRequests)

	// 3. 挂载内嵌静态前端资源
	subFS, err := assetsFS()
	if err != nil {
		s.logger.Printf("【Web控制台】【初始化失败】加载内嵌资源失败: %v", err)
		return mux
	}
	fileServer := http.FileServer(http.FS(subFS))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeAPIError(w, http.StatusNotFound, "接口不存在")
			return
		}

		// 针对根路径或前端路由回退返回 index.html
		cleanPath := strings.TrimPrefix(r.URL.Path, "/")
		if cleanPath == "" {
			cleanPath = "index.html"
		}
		if _, err := fs.Stat(subFS, cleanPath); err != nil {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})

	return s.withSafetyMiddleware(mux)
}

// withSafetyMiddleware 为 Web 管理接口附加基础安全头与方法保护。
// 传参：next 为下游处理器。
// 返回：包装后的 http.Handler。
func (s *Server) withSafetyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// Start 监听并异步启动本地 Web 管理服务。
// 返回：监听失败时返回错误，成功返回 nil。
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.listenAddr)
	if err != nil {
		return fmt.Errorf("监听 Web 管理地址 %s 失败: %w", s.listenAddr, err)
	}

	srv := &http.Server{
		Addr:              ln.Addr().String(),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.mu.Lock()
	s.httpServer = srv
	s.actualAddr = ln.Addr().String()
	s.mu.Unlock()

	s.logger.Printf("【Web控制台】【启动】图形化管理界面已就绪: http://%s", s.actualAddr)

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			s.logger.Printf("【Web控制台】【运行异常】服务中断: %v", err)
		}
	}()

	return nil
}

// Addr 返回当前实际监听的 TCP 地址字符串。
// 返回：例如 "127.0.0.1:18080" 的地址字符串。
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.actualAddr != "" {
		return s.actualAddr
	}
	return s.listenAddr
}

// Stop 优雅关闭 Web 管理服务。
// 返回：关闭过程中产生的错误。
func (s *Server) Stop() error {
	s.mu.Lock()
	srv := s.httpServer
	s.mu.Unlock()
	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

// writeAPIJSON 统一输出 JSON 响应数据。
// 传参：w 为响应写入器，status 为 HTTP 状态码，payload 为待序列化对象。
func writeAPIJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeAPIError 统一输出标准错误 JSON 响应。
// 传参：w 为响应写入器，status 为 HTTP 状态码，message 为人类可读错误信息。
func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeAPIJSON(w, status, map[string]interface{}{
		"ok":    false,
		"error": message,
	})
}
