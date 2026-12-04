// 封装与本地 OpenHijack Web 服务通信的 HTTP API 客户端
window.API = (function () {
  /**
   * 发起统一 JSON HTTP 请求并校验业务成功状态。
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

  /**
   * 发起允许携带业务失败详情的 JSON 请求（供上游探测与测试展示原始错误响应）。
   * 传参：url 为接口路径，payload 为请求体对象。
   * 返回：解析后的 JSON 对象。
   */
  async function postRawJSON(url, payload) {
    const resp = await fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload)
    });
    const data = await resp.json().catch(function () {
      return { ok: false, error: "服务端返回了非 JSON 响应" };
    });
    if (!resp.ok && data.ok !== false) {
      return Object.assign({ ok: false, error: "HTTP " + resp.status }, data);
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
    fetchUpstreamModels: function (payload) {
      return postRawJSON("/api/upstream/models", payload);
    },
    testUpstream: function (payload) {
      return postRawJSON("/api/upstream/test", payload);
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
