// 封装与本地 OpenHijack Web 服务通信的 HTTP API 客户端
window.API = (function () {
  /**
   * 发起统一 JSON HTTP 请求并校验响应状态。
   * 传参：url 为接口路径，options 为 fetch 配置项。
   * 返回：解析后的响应 JSON 对象。
   */
  async function requestJSON(url, options) {
    const resp = await fetch(url, Object.assign({
      headers: { "Content-Type": "application/json" }
    }, options || {}));

    const data = await resp.json().catch(function () {
      return { ok: false, error: "服务端返回了非 JSON 响应" };
    });

    if (!resp.ok || data.ok === false) {
      throw new Error(data.error || ("请求失败: HTTP " + resp.status));
    }
    return data;
  }

  return {
    getStatus: function () {
      return requestJSON("/api/status", { method: "GET" });
    },
    getConfig: function () {
      return requestJSON("/api/config", { method: "GET" });
    },
    saveConfig: function (config) {
      return requestJSON("/api/config", {
        method: "PUT",
        body: JSON.stringify({ config: config })
      });
    },
    activateGroup: function (index) {
      return requestJSON("/api/config/activate", {
        method: "POST",
        body: JSON.stringify({ index: index })
      });
    },
    getPresets: function () {
      return requestJSON("/api/presets", { method: "GET" });
    },
    previewOverride: function (payload) {
      return requestJSON("/api/preview-override", {
        method: "POST",
        body: JSON.stringify(payload)
      });
    },
    getPrompts: function () {
      return requestJSON("/api/prompts", { method: "GET" });
    },
    savePromptOverride: function (hash, overrideText) {
      return requestJSON("/api/prompts", {
        method: "PUT",
        body: JSON.stringify({ hash: hash, override: overrideText })
      });
    },
    deletePromptOverride: function (hash) {
      return requestJSON("/api/prompts?hash=" + encodeURIComponent(hash), {
        method: "DELETE"
      });
    },
    getRequests: function () {
      return requestJSON("/api/requests", { method: "GET" });
    },
    clearRequests: function () {
      return requestJSON("/api/requests", { method: "DELETE" });
    }
  };
})();
