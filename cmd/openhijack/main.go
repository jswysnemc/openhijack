package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"syscall"

	"openhijack/internal/cert"
	"openhijack/internal/config"
	"openhijack/internal/hosts"
	"openhijack/internal/proxy"
	"openhijack/internal/webui"
)

const (
	defaultListenHost = ""
	defaultListenPort = 443
	defaultWebAddr    = "127.0.0.1:18080"
)

const defaultConfigTemplate = `# OpenHijack 配置模板
# 1. 修改下方的上游地址、模型和密钥（或运行 ./openhijack web 进行图形化配置）
# 2. 客户端连接本地代理时使用 mapped_model_id 与 auth_key
# 3. 修改完成后运行 ./openhijack elevate

hijack_host = "api.openai.com"
mapped_model_id = "my-model"
auth_key = "%s"
current_config_index = 0

[[config_groups]]
name = "default"
provider = "openai_chat_completion"
api_url = "https://your-upstream-provider.example.com"
model_id = "your-upstream-model"
api_key = "your-upstream-api-key"
middle_route = "/v1"

# 请求体覆写示例（可选，支持 JSON 深度合并与 {{session_id}} 占位符）
# [config_groups.body_overrides]
# prompt_cache_key = "{{session_id}}"
# [config_groups.body_overrides.stream_options]
# include_usage = true

# 请求头覆写示例（OpenCode Go 订阅直连必填 x-opencode-session）
# [config_groups.header_overrides]
# x-opencode-session = "{{session_id}}"
# User-Agent = "openhijack-coding-agent/1.0"
`

func main() {
	if len(os.Args) > 1 && os.Args[1] == "elevate" {
		runElevate()
		return
	}

	serveCmd := flag.NewFlagSet("serve", flag.ExitOnError)
	host := serveCmd.String("host", defaultListenHost, "监听地址")
	port := serveCmd.Int("port", defaultListenPort, "监听端口")
	debug := serveCmd.Bool("debug", false, "调试模式")
	disableSSLStrict := serveCmd.Bool("disable-ssl-strict-mode", false, "禁用上游 TLS 证书校验")
	forceStream := serveCmd.Bool("force-stream", false, "强制使用流模式")
	httpMode := serveCmd.Bool("http", false, "使用纯 HTTP 模式 (不使用 TLS)")
	noManage := serveCmd.Bool("no-manage", false, "不自动管理证书和 hosts (手动指定证书时使用)")
	configPath := serveCmd.String("config", "", "配置文件路径")
	webAddr := serveCmd.String("web-addr", defaultWebAddr, "内嵌 Web 控制台监听地址")
	noWeb := serveCmd.Bool("no-web", false, "禁用伴随启动的 Web 管理控制台")

	webCmd := flag.NewFlagSet("web", flag.ExitOnError)
	standaloneWebAddr := webCmd.String("addr", defaultWebAddr, "Web 控制台监听地址")
	webConfigPath := webCmd.String("config", "", "配置文件路径")

	initCmd := flag.NewFlagSet("init", flag.ExitOnError)
	initConfigPath := initCmd.String("config", "", "配置文件路径")
	initForce := initCmd.Bool("force", false, "覆盖已存在的配置文件")

	cleanupCmd := flag.NewFlagSet("cleanup", flag.ExitOnError)

	pathsCmd := flag.NewFlagSet("paths", flag.ExitOnError)

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "serve":
		serveCmd.Parse(os.Args[2:])
		configSrc := resolveConfigPath(*configPath)
		runServe(configSrc, *host, *port, *debug, *disableSSLStrict, *forceStream, !*httpMode, *noManage, *webAddr, !*noWeb)
	case "web":
		webCmd.Parse(os.Args[2:])
		configSrc := resolveConfigPath(*webConfigPath)
		runWebStandalone(configSrc, *standaloneWebAddr)
	case "init":
		initCmd.Parse(os.Args[2:])
		runInit(resolveConfigPath(*initConfigPath), *initForce)
	case "cleanup", "uninstall":
		cleanupCmd.Parse(os.Args[2:])
		runCleanup()
	case "paths":
		pathsCmd.Parse(os.Args[2:])
		printPaths()
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, "openhijack - 本地 HTTPS 代理服务器\n\n")
	fmt.Fprintf(os.Stderr, "用法:\n")
	fmt.Fprintf(os.Stderr, "  openhijack init [选项]     生成配置模板\n")
	fmt.Fprintf(os.Stderr, "  openhijack serve [选项]    启动代理服务器与内嵌 Web 控制台 (默认 HTTPS:443)\n")
	fmt.Fprintf(os.Stderr, "  openhijack web [选项]      仅启动内嵌 Web 图形化配置控制台\n")
	fmt.Fprintf(os.Stderr, "  openhijack cleanup         移除 hosts、系统 CA 和本地证书\n")
	fmt.Fprintf(os.Stderr, "  openhijack paths           显示数据路径\n")
	fmt.Fprintf(os.Stderr, "  openhijack elevate         权限提升并启动\n\n")
	fmt.Fprintf(os.Stderr, "init 选项:\n")
	fmt.Fprintf(os.Stderr, "  --config string              配置文件路径\n")
	fmt.Fprintf(os.Stderr, "  --force                      覆盖已存在的配置文件\n\n")
	fmt.Fprintf(os.Stderr, "serve 选项:\n")
	fmt.Fprintf(os.Stderr, "  --host string                监听地址 (默认: 所有接口)\n")
	fmt.Fprintf(os.Stderr, "  --port int                   监听端口 (默认: %d)\n", defaultListenPort)
	fmt.Fprintf(os.Stderr, "  --config string              配置文件路径\n")
	fmt.Fprintf(os.Stderr, "  --web-addr string            内嵌 Web 控制台监听地址 (默认: %s)\n", defaultWebAddr)
	fmt.Fprintf(os.Stderr, "  --no-web                     禁用内嵌 Web 控制台\n")
	fmt.Fprintf(os.Stderr, "  --debug                      调试模式\n")
	fmt.Fprintf(os.Stderr, "  --http                       使用纯 HTTP 模式 (不使用 TLS)\n")
	fmt.Fprintf(os.Stderr, "  --no-manage                  不自动管理证书和 hosts\n")
	fmt.Fprintf(os.Stderr, "  --disable-ssl-strict-mode    禁用上游 TLS 证书校验\n")
	fmt.Fprintf(os.Stderr, "  --force-stream               强制使用流模式\n\n")
	fmt.Fprintf(os.Stderr, "web 选项:\n")
	fmt.Fprintf(os.Stderr, "  --addr string                Web 控制台监听地址 (默认: %s)\n", defaultWebAddr)
	fmt.Fprintf(os.Stderr, "  --config string              配置文件路径\n")
}

func generateAuthKey() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func createDefaultConfig(configPath string, force bool) (bool, error) {
	if !force {
		if _, err := os.Stat(configPath); err == nil {
			return false, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
		return false, fmt.Errorf("创建配置目录失败: %w", err)
	}

	authKey, err := generateAuthKey()
	if err != nil {
		return false, fmt.Errorf("生成默认鉴权密钥失败: %w", err)
	}

	content := fmt.Sprintf(defaultConfigTemplate, authKey)
	if err := os.WriteFile(configPath, []byte(content), 0600); err != nil {
		return false, fmt.Errorf("写入配置文件失败: %w", err)
	}

	return true, nil
}

func runInit(configPath string, force bool) {
	created, err := createDefaultConfig(configPath, force)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化配置文件失败: %v\n", err)
		os.Exit(1)
	}

	if created {
		fmt.Printf("已创建配置文件: %s\n", configPath)
	} else {
		fmt.Printf("配置文件已存在: %s\n", configPath)
	}
	fmt.Println("可通过以下方式修改配置:")
	fmt.Println("  - 运行 `./openhijack web` 在浏览器图形化配置（含 OpenCode Go 一键预设）")
	fmt.Println("  - 或手动编辑上述 config.toml 后运行 `./openhijack elevate`")
}

// runWebStandalone 仅启动内嵌 Web 图形化配置控制台，不启动本地 443 代理。
// 传参：configPath 为配置文件路径，listenAddr 为 Web 服务监听地址。
func runWebStandalone(configPath string, listenAddr string) {
	// 1. 配置文件不存在时自动生成默认模板，降低首次使用门槛
	created, err := createDefaultConfig(configPath, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化配置文件失败: %v\n", err)
		os.Exit(1)
	}
	if created {
		fmt.Printf("配置文件不存在，已自动创建模板: %s\n", configPath)
	}

	// 2. 启动内嵌静态资源的 Web 管理服务
	logger := log.New(os.Stderr, "[openhijack-web] ", log.LstdFlags|log.Lmicroseconds)
	webServer := webui.NewServer(webui.Options{
		ListenAddr: listenAddr,
		ConfigPath: configPath,
		Logger:     logger,
	})
	if err := webServer.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "启动 Web 控制台失败: %v\n", err)
		os.Exit(1)
	}

	// 3. 阻塞等待中断信号并优雅停机
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	sig := <-stop
	logger.Printf("【Web控制台】【停止】收到信号 %v，正在关闭...", sig)
	_ = webServer.Stop()
}

func runtimeHomeDir() string {
	home, err := resolveHomeDir(currentEUID(), os.Getenv("SUDO_USER"), resolveUserHome, os.UserHomeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法获取用户主目录: %v\n", err)
		os.Exit(1)
	}
	return home
}

func resolveHomeDir(euid int, sudoUser string, lookupHome func(string) string, userHomeDir func() (string, error)) (string, error) {
	if euid == 0 && sudoUser != "" {
		if home := lookupHome(sudoUser); home != "" {
			return home, nil
		}
	}

	home, err := userHomeDir()
	if err != nil {
		return "", err
	}
	if home == "" {
		return "", fmt.Errorf("用户主目录为空")
	}
	return home, nil
}

func getConfigDir() string {
	return filepath.Join(runtimeHomeDir(), ".config", "openhijack")
}

func getDataDir() string {
	return filepath.Join(runtimeHomeDir(), ".local", "share", "openhijack")
}

func resolveConfigPath(configPath string) string {
	if configPath != "" {
		return configPath
	}
	if envPath := os.Getenv("OPENHIJACK_CONFIG"); envPath != "" {
		return envPath
	}
	return filepath.Join(getConfigDir(), "config.toml")
}

func runServe(configPath string, host string, port int, debug bool, disableSSLStrict bool, forceStream bool, useTLS bool, noManage bool, webAddr string, enableWeb bool) {
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "配置文件不存在: %s\n请先运行 `openhijack init` 或 `openhijack web` 生成并修改上游配置。\n", configPath)
		os.Exit(1)
	}

	logger := log.New(os.Stderr, "[openhijack] ", log.LstdFlags|log.Lmicroseconds)
	dataDir := getDataDir()

	// 预先加载配置读取自定义本地劫持域名（默认 api.openai.com）
	loadedCfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载配置失败: %v\n", err)
		os.Exit(1)
	}
	hijackHost := loadedCfg.EffectiveHijackHost()

	var tlsCertFile, tlsKeyFile string
	var cleanupFn func()

	if useTLS && !noManage {
		certMgr := cert.NewCertManagerWithDomain(dataDir, hijackHost)
		hostsMgr := hosts.NewHostsManagerWithDomain(dataDir, hijackHost)

		if !certMgr.HasCA() {
			logger.Printf("【系统环境】【证书管理】CA 证书不存在，开始生成...")
			if err := certMgr.GenerateCA(logger.Printf); err != nil {
				fmt.Fprintf(os.Stderr, "生成 CA 证书失败: %v\n", err)
				os.Exit(1)
			}
		} else {
			logger.Printf("【系统环境】【证书管理】CA 证书已存在")
		}

		if !certMgr.HasServerCert() {
			logger.Printf("【系统环境】【证书管理】服务器证书不存在或域名已变更 (%s)，开始签发...", hijackHost)
			if err := certMgr.GenerateServerCert(logger.Printf); err != nil {
				fmt.Fprintf(os.Stderr, "生成服务器证书失败: %v\n", err)
				os.Exit(1)
			}
		} else {
			logger.Printf("【系统环境】【证书管理】服务器证书已存在 (%s)", hijackHost)
		}

		if err := cert.InstallCACert(certMgr.CACertFile(), logger.Printf); err != nil {
			fmt.Fprintf(os.Stderr, "安装 CA 证书到系统失败: %v\n", err)
			os.Exit(1)
		}

		if err := hostsMgr.AddEntry(logger.Printf); err != nil {
			fmt.Fprintf(os.Stderr, "修改 hosts 文件失败: %v\n", err)
			os.Exit(1)
		}

		tlsCertFile, tlsKeyFile = certMgr.TLSCert()

		cleanupFn = func() {
			cleanupRuntimeState(dataDir, logger.Printf)
		}
	} else if useTLS && noManage {
		certMgr := cert.NewCertManagerWithDomain(dataDir, hijackHost)
		tlsCertFile, tlsKeyFile = certMgr.TLSCert()
	}

	var webServer *webui.Server
	wrappedCleanup := func() {
		if webServer != nil {
			_ = webServer.Stop()
		}
		if cleanupFn != nil {
			cleanupFn()
		}
	}

	opts := proxy.ServeOptions{
		ConfigPath:       configPath,
		Host:             host,
		Port:             port,
		UseTLS:           useTLS,
		DebugMode:        debug,
		DisableSSLStrict: disableSSLStrict,
		ForceStream:      forceStream,
		TLSCertFile:      tlsCertFile,
		TLSKeyFile:       tlsKeyFile,
		CleanupFn:        wrappedCleanup,
	}

	server, err := proxy.NewProxyServer(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "创建代理服务器失败: %v\n", err)
		os.Exit(1)
	}

	if err := server.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "启动代理服务器失败: %v\n", err)
		wrappedCleanup()
		os.Exit(1)
	}

	// 启动伴随式内嵌 Web 管理控制台（端口占用时不影响代理核心服务运行）
	if enableWeb {
		webServer = webui.NewServer(webui.Options{
			ListenAddr:  webAddr,
			ConfigPath:  configPath,
			ProxyServer: server,
			Logger:      logger,
		})
		if err := webServer.Start(); err != nil {
			logger.Printf("【Web控制台】【启动失败】无法启动 Web 控制台 (%v)，代理服务仍正常运行，可通过 --web-addr 指定其他端口", err)
			webServer = nil
		}
	}

	server.Wait()
}

func cleanupRuntimeState(dataDir string, logf func(string, ...interface{})) {
	hostsMgr := hosts.NewHostsManager(dataDir)

	logf("清理: 移除 hosts 条目...")
	if err := hostsMgr.RemoveEntry(logf); err != nil {
		logf("清理 hosts 失败: %v", err)
	}

	logf("清理: 移除系统 CA 信任...")
	cert.RemoveCACert(logf)
}

func cleanupInstallation(dataDir string, logf func(string, ...interface{})) error {
	cleanupRuntimeState(dataDir, logf)

	certMgr := cert.NewCertManager(dataDir)
	hostsMgr := hosts.NewHostsManager(dataDir)

	var errs []error
	if err := certMgr.RemoveLocalArtifacts(logf); err != nil {
		errs = append(errs, fmt.Errorf("移除本地证书失败: %w", err))
	}
	if err := hostsMgr.RemoveBackup(logf); err != nil {
		errs = append(errs, fmt.Errorf("移除 hosts 备份失败: %w", err))
	}
	if err := os.Remove(dataDir); err != nil {
		if !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTEMPTY) {
			errs = append(errs, fmt.Errorf("移除数据目录失败: %w", err))
		}
	} else {
		logf("已移除数据目录: %s", dataDir)
	}
	return errors.Join(errs...)
}

func runCleanup() {
	if !isElevated() {
		if err := relaunchElevatedCleanup(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "权限提升执行失败: %v\n", err)
			os.Exit(1)
		}
		return
	}

	logger := log.New(os.Stderr, "[openhijack] ", log.LstdFlags|log.Lmicroseconds)
	if err := cleanupInstallation(getDataDir(), logger.Printf); err != nil {
		fmt.Fprintf(os.Stderr, "清理失败: %v\n", err)
		os.Exit(1)
	}
}

func runElevate() {
	configOverride, forwardedArgs, err := parseElevateArgs(os.Args[2:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "解析 elevate 参数失败: %v\n", err)
		os.Exit(1)
	}

	configSrc := resolveConfigPath(configOverride)
	configSrc, err = filepath.Abs(configSrc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解析配置文件路径失败: %v\n", err)
		os.Exit(1)
	}

	if _, err := os.Stat(configSrc); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "配置文件不存在: %s\n请先运行 `openhijack init` 或 `openhijack web` 生成模板并修改上游配置。\n", configSrc)
		os.Exit(1)
	}

	if !isElevated() {
		if err := relaunchElevatedServe(configSrc, forwardedArgs); err != nil {
			fmt.Fprintf(os.Stderr, "权限提升执行失败: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := runServeWithCurrentPrivileges(configSrc, forwardedArgs); err != nil {
		fmt.Fprintf(os.Stderr, "启动代理服务器失败: %v\n", err)
		os.Exit(1)
	}
}

func resolveUserHome(username string) string {
	if u, err := user.Lookup(username); err == nil {
		return u.HomeDir
	}
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	return "/home/" + username
}

func printPaths() {
	configDir := getConfigDir()
	configFile := filepath.Join(configDir, "config.toml")
	dataDir := getDataDir()
	hijackHost := config.DefaultHijackHost
	if cfg, err := config.Load(configFile); err == nil {
		hijackHost = cfg.EffectiveHijackHost()
	}
	certMgr := cert.NewCertManagerWithDomain(dataDir, hijackHost)
	hostsMgr := hosts.NewHostsManagerWithDomain(dataDir, hijackHost)
	fmt.Printf("配置目录:     %s\n", configDir)
	fmt.Printf("配置文件:     %s\n", configFile)
	fmt.Printf("劫持域名:     %s\n", hijackHost)
	fmt.Printf("数据目录:     %s\n", dataDir)
	fmt.Printf("CA 目录:      %s\n", certMgr.CADir())
	fmt.Printf("CA 证书:      %s\n", certMgr.CACertFile())
	fmt.Printf("CA 私钥:      %s\n", certMgr.CAKeyFile())
	fmt.Printf("服务器证书:   %s\n", certMgr.SrvCertFile())
	fmt.Printf("服务器私钥:   %s\n", certMgr.SrvKeyFile())
	fmt.Printf("Hosts 备份:   %s\n", hostsMgr.BackupPath())
}
