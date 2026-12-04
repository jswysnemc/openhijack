// 生成 Linux/macOS(Bash)、Windows(PowerShell) 与 Windows(CMD) 可直接执行的 curl 测试命令
window.CurlBuilder = (function () {
  const osTabs = document.getElementById("curl-os-tabs");
  const endpointTabs = document.getElementById("curl-endpoint-tabs");
  const testModelInput = document.getElementById("curl-test-model");
  const authHint = document.getElementById("curl-auth-hint");
  const outputPre = document.getElementById("curl-command-output");
  const copyBtn = document.getElementById("btn-copy-curl");

  let activeOS = "linux";
  let activeEndpoint = "chat";
  let lastState = null;

  /**
   * 初始化测试命令面板的平台切换、接口切换与复制交互。
   * 传参：getContextFn 返回包含 status、config、group 的上下文对象。
   */
  function init(getContextFn) {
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
   * 依据当前代理状态与选中配置组刷新 curl 测试命令。
   * 传参：ctx 包含 status、config、group 字段。
   */
  function render(ctx) {
    if (!ctx || !ctx.config || !ctx.group) return;
    lastState = ctx;

    // 1. 解析本地代理基址（监听全网卡 :8787 时展示为 127.0.0.1:8787，HTTPS:443 展示为 api.openai.com）
    const proxy = ctx.status && ctx.status.proxy ? ctx.status.proxy : null;
    const baseURL = resolveProxyBaseURL(proxy);
    const routePrefix = normalizeRoutePrefix(ctx.group.middle_route);
    const fullURL = activeEndpoint === "models"
      ? baseURL + routePrefix + "/models"
      : baseURL + routePrefix + "/chat/completions";

    // 2. 推导测试用的模型名与 Authorization 密钥提示
    const defaultModel = ctx.group.transparent_model
      ? (ctx.group.model_id || "kimi-k3")
      : (ctx.config.mapped_model_id || "my-model");
    if (!testModelInput.value.trim()) {
      testModelInput.placeholder = defaultModel;
    }
    const modelName = testModelInput.value.trim() || defaultModel;

    let authToken = "";
    if (ctx.group.passthrough_auth) {
      authToken = "<你的上游_API_KEY>";
      authHint.textContent = "鉴权透明模式：直接填上游真实 API Key（例如 OpenCode Go 密钥）";
    } else if (ctx.config.auth_key) {
      authToken = ctx.config.auth_key;
      authHint.textContent = "本地鉴权模式：使用全局 auth_key 访问本地代理";
    } else {
      authToken = "";
      authHint.textContent = "未设置本地 auth_key，无需携带 Authorization 头";
    }

    // 3. 构造示例请求体
    const payload = JSON.stringify({
      model: modelName,
      stream: false,
      messages: [{ role: "user", content: "Reply with OK only." }]
    });

    // 4. 按所选操作系统和终端语法生成命令
    let command = "";
    if (activeOS === "linux") {
      command = buildLinuxCurl(fullURL, authToken, payload, activeEndpoint);
    } else if (activeOS === "powershell") {
      command = buildPowerShellCurl(fullURL, authToken, payload, activeEndpoint);
    } else {
      command = buildCmdCurl(fullURL, authToken, payload, activeEndpoint);
    }

    outputPre.textContent = command;
  }

  function resolveProxyBaseURL(proxy) {
    if (!proxy || !proxy.running || !proxy.listen_addr) {
      return "http://127.0.0.1:8787";
    }
    const addr = String(proxy.listen_addr);
    const parts = addr.split(":");
    const port = parts.length > 1 ? parts[parts.length - 1] : "443";
    const hostPart = parts.slice(0, -1).join(":");

    if (proxy.use_tls) {
      if (port === "443") {
        return "https://api.openai.com";
      }
      return "https://" + (hostPart || "127.0.0.1") + ":" + port;
    }

    const displayHost = (!hostPart || hostPart === "0.0.0.0" || hostPart === "::") ? "127.0.0.1" : hostPart;
    return "http://" + displayHost + ":" + port;
  }

  function normalizeRoutePrefix(middleRoute) {
    const cleaned = String(middleRoute || "/v1").trim().replace(/\/+$/, "");
    if (!cleaned || cleaned === "/") {
      return "/v1";
    }
    return cleaned.startsWith("/") ? cleaned : "/" + cleaned;
  }

  function buildLinuxCurl(url, token, payload, endpoint) {
    if (endpoint === "models") {
      const lines = ['curl -sS "' + url + '"'];
      if (token) {
        lines[0] += " \\";
        lines.push('  -H "Authorization: Bearer ' + token + '"');
      }
      return lines.join("\n");
    }

    const lines = [
      'curl -sS -X POST "' + url + '" \\',
      '  -H "Content-Type: application/json" \\'
    ];
    if (token) {
      lines.push('  -H "Authorization: Bearer ' + token + '" \\');
    }
    lines.push("  -d '" + payload.replace(/'/g, "'\\''") + "'");
    return lines.join("\n");
  }

  function buildPowerShellCurl(url, token, payload, endpoint) {
    if (endpoint === "models") {
      const lines = ['curl.exe -sS "' + url + '"'];
      if (token) {
        lines[0] += " `";
        lines.push('  -H "Authorization: Bearer ' + token + '"');
      }
      return lines.join("\n");
    }

    // PowerShell 使用 here-string 传递 JSON 给 curl.exe --data-binary @-，避免引号转义报错
    const lines = [
      "$body = @'",
      payload,
      "'@",
      '$body | curl.exe -sS -X POST "' + url + '" `',
      '  -H "Content-Type: application/json" `'
    ];
    if (token) {
      lines.push('  -H "Authorization: Bearer ' + token + '" `');
    }
    lines.push("  --data-binary @-");
    return lines.join("\n");
  }

  function buildCmdCurl(url, token, payload, endpoint) {
    if (endpoint === "models") {
      const lines = ['curl.exe -sS "' + url + '"'];
      if (token) {
        lines[0] += " ^";
        lines.push('  -H "Authorization: Bearer ' + token + '"');
      }
      return lines.join("\n");
    }

    const escaped = payload.replace(/"/g, '\\"');
    const lines = [
      'curl.exe -sS -X POST "' + url + '" ^',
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
