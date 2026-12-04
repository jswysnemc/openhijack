// 生成 Linux/macOS(Bash)、Windows(PowerShell) 与 Windows(CMD) 可直接执行的 curl 测试命令，支持 127.0.0.1 与劫持域名切换
window.CurlBuilder = (function () {
  const targetTabs = document.getElementById("curl-target-tabs");
  const btnTargetLocal = document.getElementById("btn-curl-target-local");
  const btnTargetHijack = document.getElementById("btn-curl-target-hijack");
  const targetHint = document.getElementById("curl-target-hint");
  const osTabs = document.getElementById("curl-os-tabs");
  const endpointTabs = document.getElementById("curl-endpoint-tabs");
  const testModelInput = document.getElementById("curl-test-model");
  const authHint = document.getElementById("curl-auth-hint");
  const outputPre = document.getElementById("curl-command-output");
  const copyBtn = document.getElementById("btn-copy-curl");

  let activeTarget = "local";
  let activeOS = "linux";
  let activeEndpoint = "chat";

  /**
   * 初始化测试命令面板的目标地址切换、终端平台切换、接口切换与复制交互。
   * 传参：getContextFn 返回包含 status、config、group 的上下文对象。
   */
  function init(getContextFn) {
    targetTabs.querySelectorAll(".seg-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        activeTarget = btn.getAttribute("data-target");
        targetTabs.querySelectorAll(".seg-btn").forEach(function (b) {
          b.classList.toggle("active", b === btn);
        });
        render(getContextFn());
      });
    });

    osTabs.querySelectorAll(".seg-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        activeOS = btn.getAttribute("data-os");
        osTabs.querySelectorAll(".seg-btn").forEach(function (b) {
          b.classList.toggle("active", b === btn);
        });
        render(getContextFn());
      });
    });

    endpointTabs.querySelectorAll(".seg-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        activeEndpoint = btn.getAttribute("data-endpoint");
        endpointTabs.querySelectorAll(".seg-btn").forEach(function (b) {
          b.classList.toggle("active", b === btn);
        });
        render(getContextFn());
      });
    });

    testModelInput.addEventListener("input", function () {
      render(getContextFn());
    });

    copyBtn.addEventListener("click", copyCurrentCommand);
  }

  /**
   * 依据当前代理状态、劫持域名与选中配置组刷新 curl 测试命令。
   * 传参：ctx 包含 status、config、group 字段。
   */
  function render(ctx) {
    if (!ctx || !ctx.config || !ctx.group) return;

    const proxy = ctx.status && ctx.status.proxy ? ctx.status.proxy : null;
    const hijackHost = normalizeHost(ctx.config.hijack_host);
    const localInfo = resolveLocalBaseURL(proxy);
    const hijackInfo = resolveHijackBaseURL(proxy, hijackHost);

    // 1. 更新两个目标切换按钮上的真实地址标签
    btnTargetLocal.textContent = "127.0.0.1 (" + localInfo.portLabel + ")";
    btnTargetHijack.textContent = "劫持域名 (" + hijackHost + ")";

    const chosen = activeTarget === "hijack" ? hijackInfo : localInfo;
    targetHint.textContent = chosen.hint;

    const routePrefix = normalizeRoutePrefix(ctx.group.middle_route);
    const fullURL = activeEndpoint === "models"
      ? chosen.baseURL + routePrefix + "/models"
      : chosen.baseURL + routePrefix + "/chat/completions";

    // 2. 推导测试模型名与 Authorization 鉴权提示
    const defaultModel = ctx.group.transparent_model
      ? (ctx.group.model_id || "kimi-k3")
      : (ctx.config.mapped_model_id || "my-model");
    testModelInput.placeholder = defaultModel;
    const modelName = testModelInput.value.trim() || defaultModel;

    let authToken = "";
    if (ctx.group.passthrough_auth) {
      authToken = "<你的上游_API_KEY>";
      authHint.textContent = "鉴权透明模式：请填入上游真实 API Key（如 OpenCode Go 密钥）";
    } else if (ctx.config.auth_key) {
      authToken = ctx.config.auth_key;
      authHint.textContent = "本地鉴权模式：使用全局 auth_key 访问本地代理";
    } else {
      authToken = "";
      authHint.textContent = "未设置本地 auth_key，无需携带 Authorization 请求头";
    }

    // 3. 构造示例请求体并按终端类型生成命令
    const payload = JSON.stringify({
      model: modelName,
      stream: false,
      messages: [{ role: "user", content: "Reply with OK only." }]
    });

    const extraFlag = chosen.insecureFlag ? " -k" : "";
    let command = "";
    if (activeOS === "linux") {
      command = buildLinuxCurl(fullURL, authToken, payload, activeEndpoint, extraFlag);
    } else if (activeOS === "powershell") {
      command = buildPowerShellCurl(fullURL, authToken, payload, activeEndpoint, extraFlag);
    } else {
      command = buildCmdCurl(fullURL, authToken, payload, activeEndpoint, extraFlag);
    }

    outputPre.textContent = command;
  }

  function resolveLocalBaseURL(proxy) {
    if (!proxy || !proxy.running || !proxy.listen_addr) {
      return {
        baseURL: "http://127.0.0.1:8787",
        portLabel: ":8787",
        insecureFlag: false,
        hint: "本地直连 127.0.0.1（不依赖 hosts 替换与系统证书）"
      };
    }

    const parts = String(proxy.listen_addr).split(":");
    const port = parts.length > 1 ? parts[parts.length - 1] : (proxy.use_tls ? "443" : "8787");
    if (proxy.use_tls) {
      const suffix = port === "443" ? "" : (":" + port);
      return {
        baseURL: "https://127.0.0.1" + suffix,
        portLabel: ":" + port,
        insecureFlag: true,
        hint: "直连本机 HTTPS 监听端口（已附带 -k 跳过 IP 证书名校验）"
      };
    }

    return {
      baseURL: "http://127.0.0.1:" + port,
      portLabel: ":" + port,
      insecureFlag: false,
      hint: "直连本机 HTTP 监听端口，适合快速验证请求体与请求头覆写"
    };
  }

  function resolveHijackBaseURL(proxy, hijackHost) {
    if (proxy && proxy.running && !proxy.use_tls) {
      return {
        baseURL: "https://" + hijackHost,
        insecureFlag: false,
        hint: "当前以 --http 调试运行；使用劫持域名测试请用 elevate 或 serve(HTTPS:443) 启动以写入 hosts 并注入 CA"
      };
    }

    const parts = proxy && proxy.listen_addr ? String(proxy.listen_addr).split(":") : [];
    const port = parts.length > 1 ? parts[parts.length - 1] : "443";
    const suffix = (port && port !== "443") ? (":" + port) : "";
    return {
      baseURL: "https://" + hijackHost + suffix,
      insecureFlag: false,
      hint: "通过系统 hosts 与已安装 CA 证书访问劫持域名，模拟真实客户端请求"
    };
  }

  function normalizeHost(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return "api.openai.com";
    try {
      const candidate = trimmed.indexOf("://") !== -1 ? trimmed : ("https://" + trimmed);
      const u = new URL(candidate);
      if (u.hostname) return u.hostname.toLowerCase();
    } catch (_) {}
    return trimmed.replace(/^https?:\/\//i, "").split(/[/:?#]/)[0].toLowerCase() || "api.openai.com";
  }

  function normalizeRoutePrefix(middleRoute) {
    const cleaned = String(middleRoute || "/v1").trim().replace(/\/+$/, "");
    if (!cleaned || cleaned === "/") return "/v1";
    return cleaned.startsWith("/") ? cleaned : "/" + cleaned;
  }

  function buildLinuxCurl(url, token, payload, endpoint, extraFlag) {
    if (endpoint === "models") {
      const lines = ["curl -sS" + extraFlag + ' "' + url + '"'];
      if (token) {
        lines[0] += " \\";
        lines.push('  -H "Authorization: Bearer ' + token + '"');
      }
      return lines.join("\n");
    }

    const lines = [
      "curl -sS" + extraFlag + ' -X POST "' + url + '" \\',
      '  -H "Content-Type: application/json" \\'
    ];
    if (token) {
      lines.push('  -H "Authorization: Bearer ' + token + '" \\');
    }
    lines.push("  -d '" + payload.replace(/'/g, "'\\''") + "'");
    return lines.join("\n");
  }

  function buildPowerShellCurl(url, token, payload, endpoint, extraFlag) {
    if (endpoint === "models") {
      const lines = ["curl.exe -sS" + extraFlag + ' "' + url + '"'];
      if (token) {
        lines[0] += " `";
        lines.push('  -H "Authorization: Bearer ' + token + '"');
      }
      return lines.join("\n");
    }

    const lines = [
      "$body = @'",
      payload,
      "'@",
      "$body | curl.exe -sS" + extraFlag + ' -X POST "' + url + '" `',
      '  -H "Content-Type: application/json" `'
    ];
    if (token) {
      lines.push('  -H "Authorization: Bearer ' + token + '" `');
    }
    lines.push("  --data-binary @-");
    return lines.join("\n");
  }

  function buildCmdCurl(url, token, payload, endpoint, extraFlag) {
    if (endpoint === "models") {
      const lines = ["curl.exe -sS" + extraFlag + ' "' + url + '"'];
      if (token) {
        lines[0] += " ^";
        lines.push('  -H "Authorization: Bearer ' + token + '"');
      }
      return lines.join("\n");
    }

    const escaped = payload.replace(/"/g, '\\"');
    const lines = [
      "curl.exe -sS" + extraFlag + ' -X POST "' + url + '" ^',
      '  -H "Content-Type: application/json" ^'
    ];
    if (token) {
      lines.push('  -H "Authorization: Bearer ' + token + '" ^');
    }
    lines.push('  -d "' + escaped + '"');
    return lines.join("\n");
  }

  async function copyCurrentCommand() {
    const text = outputPre.textContent || "";
    if (!text) return;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const tmp = document.createElement("textarea");
        tmp.value = text;
        document.body.appendChild(tmp);
        tmp.select();
        document.execCommand("copy");
        document.body.removeChild(tmp);
      }
      window.UI.showToast("测试命令已复制到剪贴板", "success");
    } catch (err) {
      window.UI.showToast("复制失败，请手动选中复制", "error");
    }
  }

  return {
    init: init,
    render: render
  };
})();
