// 管理获取上游模型列表、模型快速点选与一键实测上游连通性交互
window.UpstreamTester = (function () {
  const testKeyInput = document.getElementById("upstream-test-key");
  const btnFetchModels = document.getElementById("btn-fetch-models");
  const btnTestUpstream = document.getElementById("btn-test-upstream");
  const modelsBox = document.getElementById("upstream-models-box");
  const modelsCount = document.getElementById("upstream-models-count");
  const modelsFilter = document.getElementById("upstream-models-filter");
  const modelsList = document.getElementById("upstream-models-list");
  const testResultBox = document.getElementById("upstream-test-result");
  const curlTestModelInput = document.getElementById("curl-test-model");

  let hooks = null;
  let cachedModels = [];

  /**
   * 初始化上游模型获取与测试面板事件监听。
   * 传参：opts 包含 getConfig、getGroup、syncOverrides 与 onSelectModel 回调。
   */
  function init(opts) {
    hooks = opts;

    btnFetchModels.addEventListener("click", handleFetchModels);
    btnTestUpstream.addEventListener("click", handleTestUpstream);
    modelsFilter.addEventListener("input", renderModelChips);
  }

  /**
   * 切换配置组时重置模型列表与上次测试结果，避免不同上游数据混淆。
   */
  function resetView() {
    cachedModels = [];
    modelsFilter.value = "";
    modelsBox.classList.add("hidden");
    testResultBox.classList.add("hidden");
    testResultBox.innerHTML = "";
  }

  /**
   * 调用后端接口向当前编辑中的上游获取可用模型列表。
   */
  async function handleFetchModels() {
    if (!hooks || !hooks.syncOverrides()) {
      window.UI.showToast("请先修正请求体覆写中的语法错误", "error");
      return;
    }

    const cfg = hooks.getConfig();
    const group = hooks.getGroup();
    if (!cfg || !group) return;
    if (!group.api_url || !group.api_url.trim()) {
      window.UI.showToast("请先填写上游 API 基础地址", "error");
      return;
    }

    setBusy(btnFetchModels, true, "获取中...");
    try {
      const res = await window.API.fetchUpstreamModels({
        group: group,
        test_api_key: testKeyInput.value.trim(),
        prompt_cache_bucket_id: cfg.prompt_cache_bucket_id || ""
      });

      if (!res.ok) {
        window.UI.showToast(res.error || "获取上游模型失败", "error");
        renderErrorResult("获取模型失败", res);
        return;
      }

      cachedModels = Array.isArray(res.models) ? res.models : [];
      modelsBox.classList.remove("hidden");
      modelsFilter.value = "";
      renderModelChips();

      const msg = cachedModels.length > 0
        ? ("已获取 " + cachedModels.length + " 个上游模型 (" + (res.duration_ms || 0) + " ms)，点击模型名可快速填入")
        : "上游返回成功，但模型列表为空";
      window.UI.showToast(msg, cachedModels.length > 0 ? "success" : "info");
    } catch (err) {
      window.UI.showToast("获取上游模型失败: " + err.message, "error");
    } finally {
      setBusy(btnFetchModels, false, "获取上游模型");
    }
  }

  function renderModelChips() {
    const keyword = modelsFilter.value.trim().toLowerCase();
    const filtered = cachedModels.filter(function (id) {
      return !keyword || id.toLowerCase().indexOf(keyword) !== -1;
    });

    modelsCount.textContent = "模型 (" + filtered.length + "/" + cachedModels.length + ")，点击选用";
    modelsList.innerHTML = "";

    if (filtered.length === 0) {
      const empty = document.createElement("span");
      empty.className = "card-subtitle";
      empty.textContent = "无匹配模型";
      modelsList.appendChild(empty);
      return;
    }

    filtered.forEach(function (modelID) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "model-chip mono";
      btn.textContent = modelID;
      btn.title = "点击设为测试模型（映射模式下同时更新上游目标模型）";
      btn.addEventListener("click", function () {
        curlTestModelInput.value = modelID;
        if (hooks && hooks.onSelectModel) {
          hooks.onSelectModel(modelID);
        }
        window.UI.showToast("已选用模型: " + modelID, "success");
      });
      modelsList.appendChild(btn);
    });
  }

  /**
   * 按当前覆写规则向上游发起真实最小对话测试，验证连通性、鉴权与覆写是否被接受。
   */
  async function handleTestUpstream() {
    if (!hooks || !hooks.syncOverrides()) {
      window.UI.showToast("请先修正请求体覆写中的语法错误", "error");
      return;
    }

    const cfg = hooks.getConfig();
    const group = hooks.getGroup();
    if (!cfg || !group) return;
    if (!group.api_url || !group.api_url.trim()) {
      window.UI.showToast("请先填写上游 API 基础地址", "error");
      return;
    }

    const testModel = curlTestModelInput.value.trim() || group.model_id || cfg.mapped_model_id || "";
    if (!testModel) {
      window.UI.showToast("请先填写“测试模型名”或点击上方“获取上游模型”点选模型", "error");
      return;
    }

    setBusy(btnTestUpstream, true, "测试中...");
    try {
      const res = await window.API.testUpstream({
        group: group,
        mapped_model_id: cfg.mapped_model_id || "",
        prompt_cache_bucket_id: cfg.prompt_cache_bucket_id || "",
        test_api_key: testKeyInput.value.trim(),
        test_model: testModel,
        prompt: "Reply with OK only."
      });

      renderTestResult(res);
      if (res.ok) {
        window.UI.showToast("上游测试通过 (" + (res.duration_ms || 0) + " ms)", "success");
      } else {
        window.UI.showToast(res.error || "上游测试未通过", "error");
      }
    } catch (err) {
      window.UI.showToast("上游测试请求异常: " + err.message, "error");
    } finally {
      setBusy(btnTestUpstream, false, "测试上游对话");
    }
  }

  function renderErrorResult(title, res) {
    testResultBox.classList.remove("hidden");
    testResultBox.innerHTML =
      '<div class="test-result-head">' +
        '<span class="mini-badge error">' + window.UI.escapeHtml(title) + "</span>" +
        '<span class="mono">' + window.UI.escapeHtml(String(res.duration_ms || 0)) + " ms</span>" +
      "</div>" +
      '<div class="mono">' + window.UI.escapeHtml(res.url || "") + "</div>" +
      '<pre class="code-pre mono">' + window.UI.escapeHtml(res.error || "未知错误") + "</pre>";
  }

  function renderTestResult(res) {
    testResultBox.classList.remove("hidden");
    const statusLabel = res.ok
      ? ("通过 · HTTP " + (res.status_code || 200))
      : ("失败" + (res.status_code ? (" · HTTP " + res.status_code) : ""));
    const badgeClass = res.ok ? "mini-badge active" : "mini-badge error";

    const replyBlock = res.reply
      ? '<div class="field"><span class="field-label">模型回复</span><pre class="code-pre mono">' + window.UI.escapeHtml(res.reply) + "</pre></div>"
      : "";

    const rawText = res.raw_response || res.error || "";
    const detailBlock =
      '<details class="fold-panel">' +
        '<summary class="fold-summary">查看原始响应与发出的请求头</summary>' +
        '<div class="pane-label mt-xs">上游返回</div>' +
        '<pre class="code-pre mono">' + window.UI.escapeHtml(rawText || "(空)") + "</pre>" +
        '<div class="pane-label mt-xs">本次发出的请求头 (已脱敏)</div>' +
        '<pre class="code-pre mono">' + window.UI.escapeHtml(JSON.stringify(res.sent_headers || {}, null, 2)) + "</pre>" +
      "</details>";

    testResultBox.innerHTML =
      '<div class="test-result-head">' +
        '<span class="' + badgeClass + '">' + window.UI.escapeHtml(statusLabel) + "</span>" +
        '<span class="mono">' + window.UI.escapeHtml((res.model || "-") + " · " + (res.duration_ms || 0) + " ms") + "</span>" +
      "</div>" +
      replyBlock +
      detailBlock;
  }

  function setBusy(btn, busy, label) {
    btn.disabled = busy;
    btn.textContent = label;
  }

  return {
    init: init,
    resetView: resetView
  };
})();
