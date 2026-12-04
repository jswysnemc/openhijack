// OpenHijack 控制台主状态管理：三步式配置、透明/劫持一键模式切换、测试命令联动与请求日志
(function () {
  const state = {
    config: null,
    configPath: "",
    selectedGroupIndex: 0,
    status: null,
    dirty: false
  };

  const els = {
    statusBadge: document.getElementById("status-badge"),
    summaryRoute: document.getElementById("summary-route"),
    summaryConfigPath: document.getElementById("summary-config-path"),
    btnReload: document.getElementById("btn-reload"),
    btnSaveAll: document.getElementById("btn-save-all"),
    groupList: document.getElementById("group-list"),
    btnAddGroup: document.getElementById("btn-add-group"),
    btnActivateGroup: document.getElementById("btn-activate-group"),
    btnCloneGroup: document.getElementById("btn-clone-group"),
    btnDeleteGroup: document.getElementById("btn-delete-group"),
    fieldHijackHost: document.getElementById("field-hijack-host"),
    hijackEffectPreview: document.getElementById("hijack-effect-preview"),
    hijackLoopWarning: document.getElementById("hijack-loop-warning"),
    editorHeading: document.getElementById("editor-group-heading"),
    computedPreview: document.getElementById("computed-upstream-preview"),
    modeBtnTransparent: document.getElementById("mode-btn-transparent"),
    modeBtnHijack: document.getElementById("mode-btn-hijack"),
    hijackExtraFields: document.getElementById("hijack-extra-fields"),
    optTransparentModel: document.getElementById("opt-transparent-model"),
    optPassthroughAuth: document.getElementById("opt-passthrough-auth"),
    optDisablePrompt: document.getElementById("opt-disable-prompt"),
    fieldName: document.getElementById("field-name"),
    fieldApiUrl: document.getElementById("field-api-url"),
    fieldMiddleRoute: document.getElementById("field-middle-route"),
    fieldModelId: document.getElementById("field-model-id"),
    fieldApiKey: document.getElementById("field-api-key"),
    btnToggleApiKey: document.getElementById("btn-toggle-api-key"),
    globalMappedModel: document.getElementById("global-mapped-model"),
    globalAuthKey: document.getElementById("global-auth-key"),
    globalCacheBucket: document.getElementById("global-cache-bucket"),
    btnToggleAuthKey: document.getElementById("btn-toggle-auth-key"),
    btnGenAuthKey: document.getElementById("btn-gen-auth-key"),
    promptsContainer: document.getElementById("prompts-container"),
    btnRefreshPrompts: document.getElementById("btn-refresh-prompts"),
    requestsContainer: document.getElementById("requests-container"),
    btnRefreshRequests: document.getElementById("btn-refresh-requests"),
    btnClearRequests: document.getElementById("btn-clear-requests")
  };

  function getSelectedGroup() {
    if (!state.config || !Array.isArray(state.config.config_groups)) return null;
    return state.config.config_groups[state.selectedGroupIndex] || null;
  }

  function isTransparentMode(group) {
    return Boolean(group && group.transparent_model && group.passthrough_auth && group.disable_prompt_capture);
  }

  function getCurlContext() {
    return {
      status: state.status,
      config: state.config,
      group: getSelectedGroup()
    };
  }

  /**
   * 初始化加载运行状态、配置文件与快捷预设。
   */
  async function loadAll() {
    try {
      const results = await Promise.all([
        window.API.getStatus(),
        window.API.getConfig(),
        window.API.getPresets()
      ]);

      state.status = results[0];
      state.config = results[1].config;
      state.configPath = results[1].config_path || "";

      if (state.selectedGroupIndex >= state.config.config_groups.length) {
        state.selectedGroupIndex = state.config.current_config_index || 0;
      }

      state.dirty = false;
      renderTopbar();
      renderGroupList();
      renderSelectedGroup();
      renderGlobalFields();
      window.OverrideEditor.renderPresets(results[2].presets || []);
      window.CurlBuilder.render(getCurlContext());
      updateSaveButton();
    } catch (err) {
      window.UI.showToast("初始化加载失败: " + err.message, "error");
    }
  }

  function renderTopbar() {
    const proxy = state.status && state.status.proxy ? state.status.proxy : null;
    if (proxy && proxy.running) {
      const proto = proxy.use_tls ? "HTTPS" : "HTTP";
      els.statusBadge.textContent = "代理运行中 (" + proto + " " + proxy.listen_addr + ")";
      els.statusBadge.className = "status-pill status-running";
    } else {
      els.statusBadge.textContent = "独立配置模式";
      els.statusBadge.className = "status-pill status-idle";
    }

    if (state.config && state.config.config_groups.length > 0) {
      const activeGroup = state.config.config_groups[state.config.current_config_index] || state.config.config_groups[0];
      const modeText = activeGroup.transparent_model ? "透明透传" : ((state.config.mapped_model_id || "-") + " -> " + (activeGroup.model_id || state.config.mapped_model_id));
      els.summaryRoute.textContent = (activeGroup.name || "未命名") + " · " + modeText;
    }
    els.summaryConfigPath.textContent = state.configPath || "-";
  }

  function renderGroupList() {
    els.groupList.innerHTML = "";
    if (!state.config) return;

    state.config.config_groups.forEach(function (group, idx) {
      const isSelected = idx === state.selectedGroupIndex;
      const isActive = idx === state.config.current_config_index;
      const hasBodyOv = !group.body_override_disabled && ((group.body_overrides && Object.keys(group.body_overrides).length > 0) || (group.body_delete_fields && group.body_delete_fields.length > 0));
      const hasHeaderOv = !group.header_override_disabled && group.header_overrides && Object.keys(group.header_overrides).length > 0;

      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "group-item" + (isSelected ? " selected" : "");
      btn.innerHTML =
        '<div class="group-item-top">' +
          '<span class="group-item-name">' + window.UI.escapeHtml(group.name || ("配置组 " + (idx + 1))) + "</span>" +
          (isActive ? '<span class="mini-badge active">生效中</span>' : "") +
        "</div>" +
        '<div class="group-item-meta">' + (group.transparent_model ? "透明模式 · 保留原模型" : ("映射 -> " + window.UI.escapeHtml(group.model_id || "继承全局"))) + "</div>" +
        '<div class="inline-actions">' +
          (hasBodyOv ? '<span class="mini-badge">改请求体</span>' : "") +
          (hasHeaderOv ? '<span class="mini-badge">改请求头</span>' : "") +
        "</div>";

      btn.addEventListener("click", function () {
        if (!window.OverrideEditor.syncToGroup()) {
          window.UI.showToast("当前请求体 JSON 有误，请先修正再切换", "error");
          return;
        }
        state.selectedGroupIndex = idx;
        renderGroupList();
        renderSelectedGroup();
        window.UpstreamTester.resetView();
        window.CurlBuilder.render(getCurlContext());
      });

      els.groupList.appendChild(btn);
    });
  }

  function renderSelectedGroup() {
    const group = getSelectedGroup();
    if (!group) return;

    const isActive = state.selectedGroupIndex === state.config.current_config_index;
    els.editorHeading.textContent = "配置组: " + (group.name || "未命名") + (isActive ? " (当前生效)" : "");
    els.btnActivateGroup.disabled = isActive;

    const transparent = isTransparentMode(group);
    els.modeBtnTransparent.classList.toggle("active", transparent);
    els.modeBtnHijack.classList.toggle("active", !transparent);

    // 透明模式下若未填写 model_id 与 api_key，自动隐藏映射专属字段以减少界面干扰
    els.hijackExtraFields.classList.toggle("hidden", transparent);

    els.optTransparentModel.checked = Boolean(group.transparent_model);
    els.optPassthroughAuth.checked = Boolean(group.passthrough_auth);
    els.optDisablePrompt.checked = Boolean(group.disable_prompt_capture);

    els.fieldName.value = group.name || "";
    els.fieldApiUrl.value = group.api_url || "";
    els.fieldMiddleRoute.value = group.middle_route || "";
    els.fieldModelId.value = group.model_id || "";
    els.fieldApiKey.value = group.api_key || "";

    updateComputedUpstreamPreview(group);
    updateHijackHostPreview();
    window.OverrideEditor.renderGroup(group);
  }

  function updateComputedUpstreamPreview(group) {
    const base = String(group.api_url || "").trim().replace(/\/+$/, "");
    const mid = String(group.middle_route || "").trim().replace(/\/+$/, "");
    if (!base) {
      els.computedPreview.textContent = "完整转发地址: 请填写上游 API 基础地址";
      return;
    }
    const route = mid && mid !== "/" ? mid : "";
    els.computedPreview.textContent = "完整转发地址: " + base + route + "/chat/completions";
  }

  function renderGlobalFields() {
    if (!state.config) return;
    els.fieldHijackHost.value = state.config.hijack_host || "api.openai.com";
    els.globalMappedModel.value = state.config.mapped_model_id || "";
    els.globalAuthKey.value = state.config.auth_key || "";
    els.globalCacheBucket.value = state.config.prompt_cache_bucket_id || "";
    updateHijackHostPreview();
  }

  function extractHostname(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return "";
    try {
      const candidate = trimmed.indexOf("://") !== -1 ? trimmed : ("https://" + trimmed);
      const u = new URL(candidate);
      if (u.hostname) return u.hostname.toLowerCase();
    } catch (_) {}
    return trimmed.replace(/^https?:\/\//i, "").split(/[/:?#]/)[0].toLowerCase();
  }

  function updateHijackHostPreview() {
    if (!state.config) return;
    const host = extractHostname(state.config.hijack_host) || "api.openai.com";
    els.hijackEffectPreview.textContent = "127.0.0.1 / ::1 -> " + host;

    const group = getSelectedGroup();
    const upstreamHost = group ? extractHostname(group.api_url) : "";
    if (upstreamHost && upstreamHost === host) {
      els.hijackLoopWarning.textContent = "注意：劫持域名与当前上游域名相同 (" + host + ")，开启 hosts 替换后会转发回本机造成回环。建议保留 api.openai.com 等本地占位域名。";
      els.hijackLoopWarning.classList.remove("hidden");
    } else {
      els.hijackLoopWarning.textContent = "";
      els.hijackLoopWarning.classList.add("hidden");
    }
  }

  function markDirty() {
    state.dirty = true;
    updateSaveButton();
    renderTopbar();
    window.CurlBuilder.render(getCurlContext());
  }

  function updateSaveButton() {
    const label = els.btnSaveAll.querySelector("span");
    if (label) {
      label.textContent = state.dirty ? "保存并生效 *" : "保存并生效";
    }
  }

  async function saveAllConfig() {
    if (!state.config) return;
    if (!window.OverrideEditor.syncToGroup()) {
      window.UI.showToast("请先修正请求体覆写中的语法错误", "error");
      return;
    }

    try {
      const res = await window.API.saveConfig(state.config);
      state.config = res.config;
      state.dirty = false;
      state.status = await window.API.getStatus();

      renderTopbar();
      renderGroupList();
      renderSelectedGroup();
      renderGlobalFields();
      window.CurlBuilder.render(getCurlContext());
      updateSaveButton();

      window.UI.showToast(res.reloaded ? "已保存并热重载生效" : "配置已写入 config.toml", "success");
    } catch (err) {
      window.UI.showToast(err.message, "error");
    }
  }

  async function loadPrompts() {
    try {
      const res = await window.API.getPrompts();
      els.promptsContainer.innerHTML = "";
      if (!res.available) {
        els.promptsContainer.innerHTML = '<div class="empty-state">当前为独立配置模式，请在运行 openhijack serve 时管理系统提示词。</div>';
        return;
      }
      const list = res.prompts || [];
      if (list.length === 0) {
        els.promptsContainer.innerHTML = '<div class="empty-state">暂未捕获到系统提示词。</div>';
        return;
      }

      list.forEach(function (item) {
        const card = document.createElement("div");
        card.className = "prompt-item";
        card.innerHTML =
          '<div class="prompt-head">' +
            '<span class="mono">hash: ' + window.UI.escapeHtml(item.hash.slice(0, 16)) + "</span>" +
            '<span class="mini-badge ' + (item.has_override ? "active" : "") + '">' + (item.has_override ? "已配置覆盖" : "未覆盖") + "</span>" +
          "</div>" +
          '<pre class="code-pre mono">' + window.UI.escapeHtml(item.original || "(空)") + "</pre>" +
          '<textarea class="code-textarea mono prompt-override-input" rows="4">' + window.UI.escapeHtml(item.has_override ? item.override : item.original) + "</textarea>" +
          '<div class="inline-actions">' +
            '<button type="button" class="btn btn-sm btn-primary btn-save-prompt">应用覆盖</button>' +
            '<button type="button" class="btn btn-sm btn-secondary btn-reset-prompt">恢复原始</button>' +
          "</div>";

        card.querySelector(".btn-save-prompt").addEventListener("click", async function () {
          try {
            await window.API.savePromptOverride(item.hash, card.querySelector(".prompt-override-input").value);
            window.UI.showToast("已更新提示词覆盖", "success");
            loadPrompts();
          } catch (err) {
            window.UI.showToast(err.message, "error");
          }
        });

        card.querySelector(".btn-reset-prompt").addEventListener("click", async function () {
          try {
            await window.API.deletePromptOverride(item.hash);
            window.UI.showToast("已恢复原始提示词", "success");
            loadPrompts();
          } catch (err) {
            window.UI.showToast(err.message, "error");
          }
        });

        els.promptsContainer.appendChild(card);
      });
    } catch (err) {
      window.UI.showToast("加载系统提示词失败: " + err.message, "error");
    }
  }

  async function loadRequests() {
    try {
      const res = await window.API.getRequests();
      els.requestsContainer.innerHTML = "";
      if (!res.available) {
        els.requestsContainer.innerHTML = '<div class="empty-state">当前为独立配置模式，请在运行 openhijack serve 时查看实时请求记录。</div>';
        return;
      }
      const list = res.requests || [];
      if (list.length === 0) {
        els.requestsContainer.innerHTML = '<div class="empty-state">暂无转发请求记录，可用首页的 curl 命令先发送一条测试请求。</div>';
        return;
      }

      const table = document.createElement("table");
      table.className = "data-table";
      table.innerHTML = "<thead><tr><th>时间</th><th>ID</th><th>路径</th><th>配置组</th><th>模型</th><th>状态</th><th>覆写</th><th>耗时</th></tr></thead><tbody></tbody>";

      const tbody = table.querySelector("tbody");
      list.forEach(function (entry) {
        const tr = document.createElement("tr");
        const ovFlags = [];
        if (entry.override_summary && entry.override_summary.body_modified) ovFlags.push("Body");
        if (entry.override_summary && entry.override_summary.applied_headers && entry.override_summary.applied_headers.length > 0) ovFlags.push("Header");

        tr.innerHTML =
          '<td class="mono">' + window.UI.escapeHtml((entry.timestamp || "").replace("T", " ").slice(0, 19)) + "</td>" +
          '<td class="mono">' + window.UI.escapeHtml(entry.id) + "</td>" +
          '<td class="mono">' + window.UI.escapeHtml(entry.method + " " + entry.path) + "</td>" +
          "<td>" + window.UI.escapeHtml(entry.group_name || "-") + "</td>" +
          '<td class="mono">' + window.UI.escapeHtml(entry.model || "-") + "</td>" +
          '<td class="mono">' + window.UI.escapeHtml(String(entry.status_code || "-")) + "</td>" +
          "<td>" + (ovFlags.length > 0 ? '<span class="mini-badge active">' + ovFlags.join("+") + "</span>" : "-") + "</td>" +
          '<td class="mono">' + window.UI.escapeHtml(String(entry.duration_ms || 0)) + " ms</td>";

        tr.addEventListener("click", function () {
          showRequestDetail(entry);
        });
        tbody.appendChild(tr);
      });

      els.requestsContainer.appendChild(table);
    } catch (err) {
      window.UI.showToast("加载请求记录失败: " + err.message, "error");
    }
  }

  function showRequestDetail(entry) {
    const wrap = document.createElement("div");
    wrap.className = "stack-list";
    let prettyBody = entry.request_body || "";
    try { if (prettyBody) prettyBody = JSON.stringify(JSON.parse(prettyBody), null, 2); } catch (_) {}

    wrap.innerHTML =
      '<div class="field"><span class="field-label">上游目标地址</span><div class="mono">' + window.UI.escapeHtml(entry.upstream_url || "-") + "</div></div>" +
      (entry.error ? '<div class="field"><span class="field-label">错误信息</span><pre class="code-pre mono">' + window.UI.escapeHtml(entry.error) + "</pre></div>" : "") +
      '<div class="field"><span class="field-label">上游请求头 (已脱敏)</span><pre class="code-pre mono">' + window.UI.escapeHtml(JSON.stringify(entry.request_headers || {}, null, 2)) + "</pre></div>" +
      '<div class="field"><span class="field-label">最终发往上游的请求体</span><pre class="code-pre mono">' + window.UI.escapeHtml(prettyBody || "(无请求体)") + "</pre></div>";

    window.UI.detailDialog("请求详情 [" + entry.id + "]", wrap);
  }

  function bindEvents() {
    // 1. 主导航标签切换
    document.querySelectorAll(".tab-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const tab = btn.getAttribute("data-tab");
        document.querySelectorAll(".tab-btn").forEach(function (b) {
          b.classList.toggle("active", b === btn);
        });
        document.querySelectorAll(".tab-panel").forEach(function (panel) {
          panel.classList.toggle("active", panel.id === "panel-" + tab);
        });
        if (tab === "requests") loadRequests();
        if (tab === "advanced") loadPrompts();
      });
    });

    els.btnReload.addEventListener("click", loadAll);
    els.btnSaveAll.addEventListener("click", saveAllConfig);

    // 2. 透明模式与劫持模式一键切换
    els.modeBtnTransparent.addEventListener("click", function () {
      const g = getSelectedGroup();
      if (!g) return;
      g.transparent_model = true;
      g.passthrough_auth = true;
      g.disable_prompt_capture = true;
      renderSelectedGroup();
      renderGroupList();
      markDirty();
    });

    els.modeBtnHijack.addEventListener("click", function () {
      const g = getSelectedGroup();
      if (!g) return;
      g.transparent_model = false;
      g.passthrough_auth = false;
      g.disable_prompt_capture = false;
      renderSelectedGroup();
      renderGroupList();
      markDirty();
    });

    // 3. 细粒度透明选项绑定
    [
      [els.optTransparentModel, "transparent_model"],
      [els.optPassthroughAuth, "passthrough_auth"],
      [els.optDisablePrompt, "disable_prompt_capture"]
    ].forEach(function (pair) {
      pair[0].addEventListener("change", function () {
        const g = getSelectedGroup();
        if (!g) return;
        g[pair[1]] = pair[0].checked;
        renderSelectedGroup();
        renderGroupList();
        markDirty();
      });
    });

    // 4. 基础字段输入绑定
    [
      [els.fieldName, "name"],
      [els.fieldApiUrl, "api_url"],
      [els.fieldMiddleRoute, "middle_route"],
      [els.fieldModelId, "model_id"],
      [els.fieldApiKey, "api_key"]
    ].forEach(function (pair) {
      pair[0].addEventListener("input", function () {
        const g = getSelectedGroup();
        if (!g) return;
        g[pair[1]] = pair[0].value;
        updateComputedUpstreamPreview(g);
        if (pair[1] === "api_url") {
          updateHijackHostPreview();
        }
        if (pair[1] === "name" || pair[1] === "model_id") {
          renderGroupList();
        }
        markDirty();
      });
    });

    // 5. 配置组增删改与激活（新建默认启用最小侵入透明模式）
    els.btnAddGroup.addEventListener("click", function () {
      if (!state.config) return;
      state.config.config_groups.push({
        name: "transparent-" + (state.config.config_groups.length + 1),
        provider: "openai_chat_completion",
        api_url: "https://opencode.ai/inference/go/openai",
        model_id: "",
        api_key: "",
        middle_route: "/v1",
        transparent_model: true,
        passthrough_auth: true,
        disable_prompt_capture: true,
        body_overrides: {},
        body_delete_fields: [],
        header_overrides: {}
      });
      state.selectedGroupIndex = state.config.config_groups.length - 1;
      renderGroupList();
      renderSelectedGroup();
      markDirty();
    });

    els.btnCloneGroup.addEventListener("click", function () {
      const g = getSelectedGroup();
      if (!g || !state.config) return;
      if (!window.OverrideEditor.syncToGroup()) return;
      const copy = JSON.parse(JSON.stringify(g));
      copy.name = (copy.name || "group") + "-copy";
      state.config.config_groups.push(copy);
      state.selectedGroupIndex = state.config.config_groups.length - 1;
      renderGroupList();
      renderSelectedGroup();
      markDirty();
    });

    els.btnActivateGroup.addEventListener("click", async function () {
      if (!state.config) return;
      state.config.current_config_index = state.selectedGroupIndex;
      if (state.dirty) {
        await saveAllConfig();
        return;
      }
      try {
        const res = await window.API.activateGroup(state.selectedGroupIndex);
        state.config = res.config;
        state.status = await window.API.getStatus();
        renderTopbar();
        renderGroupList();
        renderSelectedGroup();
        window.CurlBuilder.render(getCurlContext());
        window.UI.showToast("已切换当前生效配置组", "success");
      } catch (err) {
        window.UI.showToast(err.message, "error");
      }
    });

    els.btnDeleteGroup.addEventListener("click", async function () {
      if (!state.config || state.config.config_groups.length <= 1) {
        window.UI.showToast("至少需要保留一个配置组", "error");
        return;
      }
      const g = getSelectedGroup();
      const confirmed = await window.UI.confirmDialog({
        title: "删除配置组",
        message: "确认删除配置组“" + (g && g.name ? g.name : "未命名") + "”吗？",
        confirmText: "确认删除",
        danger: true
      });
      if (!confirmed) return;
      state.config.config_groups.splice(state.selectedGroupIndex, 1);
      if (state.config.current_config_index >= state.config.config_groups.length) state.config.current_config_index = 0;
      if (state.selectedGroupIndex >= state.config.config_groups.length) state.selectedGroupIndex = state.config.config_groups.length - 1;
      renderGroupList();
      renderSelectedGroup();
      markDirty();
    });

    // 6. 密钥切换、全局字段、日志与提示词按钮
    els.btnToggleApiKey.addEventListener("click", function () {
      const hidden = els.fieldApiKey.type === "password";
      els.fieldApiKey.type = hidden ? "text" : "password";
      els.btnToggleApiKey.textContent = hidden ? "隐藏" : "显示";
    });
    els.btnToggleAuthKey.addEventListener("click", function () {
      const hidden = els.globalAuthKey.type === "password";
      els.globalAuthKey.type = hidden ? "text" : "password";
      els.btnToggleAuthKey.textContent = hidden ? "隐藏" : "显示";
    });
    els.btnGenAuthKey.addEventListener("click", function () {
      if (!state.config) return;
      const key = window.UI.randomHexKey();
      state.config.auth_key = key;
      els.globalAuthKey.value = key;
      els.globalAuthKey.type = "text";
      els.btnToggleAuthKey.textContent = "隐藏";
      markDirty();
    });

    els.fieldHijackHost.addEventListener("input", function () {
      if (!state.config) return;
      state.config.hijack_host = els.fieldHijackHost.value;
      updateHijackHostPreview();
      markDirty();
    });

    els.globalMappedModel.addEventListener("input", function () {
      if (!state.config) return;
      state.config.mapped_model_id = els.globalMappedModel.value;
      markDirty();
    });
    els.globalAuthKey.addEventListener("input", function () {
      if (!state.config) return;
      state.config.auth_key = els.globalAuthKey.value;
      markDirty();
    });
    els.globalCacheBucket.addEventListener("input", function () {
      if (!state.config) return;
      state.config.prompt_cache_bucket_id = els.globalCacheBucket.value;
      markDirty();
    });

    els.btnRefreshPrompts.addEventListener("click", loadPrompts);
    els.btnRefreshRequests.addEventListener("click", loadRequests);
    els.btnClearRequests.addEventListener("click", async function () {
      const confirmed = await window.UI.confirmDialog({
        title: "清空请求记录",
        message: "确认清空当前内存中的所有转发请求记录吗？",
        confirmText: "清空",
        danger: true
      });
      if (!confirmed) return;
      try {
        await window.API.clearRequests();
        loadRequests();
        window.UI.showToast("已清空请求记录", "success");
      } catch (err) {
        window.UI.showToast(err.message, "error");
      }
    });
  }

  window.CurlBuilder.init(getCurlContext);
  window.UpstreamTester.init({
    getConfig: function () { return state.config; },
    getGroup: getSelectedGroup,
    syncOverrides: function () { return window.OverrideEditor.syncToGroup(); },
    onSelectModel: function (modelID) {
      const g = getSelectedGroup();
      if (g && !g.transparent_model) {
        g.model_id = modelID;
        els.fieldModelId.value = modelID;
        renderGroupList();
        markDirty();
      } else {
        window.CurlBuilder.render(getCurlContext());
      }
    }
  });
  window.OverrideEditor.init({
    getGroup: getSelectedGroup,
    getConfig: function () { return state.config; },
    onPresetApplied: function () {
      renderSelectedGroup();
      renderGroupList();
    },
    onChange: function () {
      markDirty();
      renderGroupList();
    }
  });
  bindEvents();
  loadAll();
})();
