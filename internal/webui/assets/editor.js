// 管理请求体可视化字段行/JSON 双模式编辑、请求头键值表、剥离字段、快捷预设与原地覆写预览
window.OverrideEditor = (function () {
  const bodyVisualWrap = document.getElementById("body-visual-wrap");
  const bodyJsonWrap = document.getElementById("body-json-wrap");
  const bodyTextarea = document.getElementById("field-body-overrides");
  const bodyStatus = document.getElementById("body-json-status");
  const toggleBody = document.getElementById("toggle-body-override");
  const btnModeVisual = document.getElementById("btn-body-mode-visual");
  const btnModeJson = document.getElementById("btn-body-mode-json");
  const btnAddBodyRow = document.getElementById("btn-add-body-row");
  const btnFormatJson = document.getElementById("btn-format-body-json");

  const inputDeleteField = document.getElementById("input-delete-field");
  const btnAddDeleteField = document.getElementById("btn-add-delete-field");
  const deleteFieldsList = document.getElementById("delete-fields-list");

  const toggleHeader = document.getElementById("toggle-header-override");
  const btnAddHeaderRow = document.getElementById("btn-add-header-row");
  const headerRows = document.getElementById("header-rows");
  const presetButtons = document.getElementById("preset-buttons");

  const inlinePreviewBox = document.getElementById("inline-preview-box");
  const previewSampleInput = document.getElementById("preview-sample-input");
  const previewOutputBody = document.getElementById("preview-output-body");
  const previewOutputHeaders = document.getElementById("preview-output-headers");
  const previewSummaryBar = document.getElementById("preview-summary-bar");
  const btnRunPreview = document.getElementById("btn-run-preview");

  let getGroupFn = null;
  let getConfigFn = null;
  let onChangeFn = null;
  let onPresetAppliedFn = null;
  let bodyEditMode = "visual";

  /**
   * 初始化编辑器事件绑定与默认模拟载荷。
   * 传参：hooks 包含 getGroup、getConfig、onChange、onPresetApplied 回调。
   */
  function init(hooks) {
    getGroupFn = hooks.getGroup;
    getConfigFn = hooks.getConfig;
    onChangeFn = hooks.onChange || function () {};
    onPresetAppliedFn = hooks.onPresetApplied || function () {};

    previewSampleInput.value = JSON.stringify({
      model: "kimi-k3",
      temperature: 0.7,
      stream: true,
      messages: [
        { role: "system", content: "You are a helpful coding assistant." },
        { role: "user", content: "Reply with OK only." }
      ]
    }, null, 2);

    // 1. 绑定子标签切换（请求体 / 请求头 / 移除字段）
    document.querySelectorAll(".subtab-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        const sub = btn.getAttribute("data-subtab");
        document.querySelectorAll(".subtab-btn").forEach(function (b) {
          b.classList.toggle("active", b === btn);
        });
        document.querySelectorAll(".subpanel").forEach(function (p) {
          p.classList.toggle("active", p.id === "subpanel-" + sub);
        });
      });
    });

    // 2. 绑定请求体双模式切换（可视化表格 <-> JSON 源码）
    btnModeVisual.addEventListener("click", function () {
      if (bodyEditMode === "json" && !syncJsonToGroup()) {
        window.UI.showToast("JSON 语法有误，修正后才能切换回可视化表格", "error");
        return;
      }
      setBodyEditMode("visual");
      const g = getGroupFn();
      if (g) renderBodyVisualRows(g.body_overrides || {});
    });

    btnModeJson.addEventListener("click", function () {
      if (bodyEditMode === "visual") {
        syncVisualRowsToGroup();
      }
      setBodyEditMode("json");
      const g = getGroupFn();
      if (g) renderBodyJsonText(g.body_overrides || {});
    });

    btnAddBodyRow.addEventListener("click", function () {
      appendBodyVisualRow("", "auto", "");
    });
    bodyTextarea.addEventListener("input", function () {
      syncJsonToGroup();
      onChangeFn();
    });
    toggleBody.addEventListener("change", function () {
      const g = getGroupFn();
      if (!g) return;
      g.body_override_disabled = !toggleBody.checked;
      onChangeFn();
    });
    btnFormatJson.addEventListener("click", formatBodyJson);

    // 3. 绑定剥离字段交互
    btnAddDeleteField.addEventListener("click", addDeleteFieldFromInput);
    inputDeleteField.addEventListener("keydown", function (ev) {
      if (ev.key === "Enter") {
        ev.preventDefault();
        addDeleteFieldFromInput();
      }
    });

    // 4. 绑定请求头交互
    toggleHeader.addEventListener("change", function () {
      const g = getGroupFn();
      if (!g) return;
      g.header_override_disabled = !toggleHeader.checked;
      onChangeFn();
    });
    btnAddHeaderRow.addEventListener("click", function () {
      appendHeaderRow("", "");
    });

    // 5. 绑定原地覆写预览按钮
    btnRunPreview.addEventListener("click", runPreview);
  }

  function setBodyEditMode(mode) {
    bodyEditMode = mode;
    const isVisual = mode === "visual";
    btnModeVisual.classList.toggle("active", isVisual);
    btnModeJson.classList.toggle("active", !isVisual);
    bodyVisualWrap.classList.toggle("hidden", !isVisual);
    btnAddBodyRow.classList.toggle("hidden", !isVisual);
    bodyJsonWrap.classList.toggle("hidden", isVisual);
    btnFormatJson.classList.toggle("hidden", isVisual);
  }

  /**
   * 将给定配置组的覆写规则渲染至编辑器界面。
   * 传参：group 为当前选中配置组。
   */
  function renderGroup(group) {
    if (!group) return;
    toggleBody.checked = !group.body_override_disabled;
    renderBodyVisualRows(group.body_overrides || {});
    renderBodyJsonText(group.body_overrides || {});
    renderDeleteFields(group.body_delete_fields || []);
    toggleHeader.checked = !group.header_override_disabled;
    renderHeaderRows(group.header_overrides || {});
  }

  /**
   * 渲染快捷场景预设按钮条。
   * 传参：list 为后端返回的预设数组。
   */
  function renderPresets(list) {
    presetButtons.innerHTML = "";
    (list || []).forEach(function (preset) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn btn-sm btn-secondary";
      btn.textContent = preset.name;
      btn.title = preset.description || "";
      btn.addEventListener("click", function () {
        applyPreset(preset);
      });
      presetButtons.appendChild(btn);
    });
  }

  /**
   * 一键合并套用所选预设到当前配置组。
   * 传参：preset 为预设模板对象。
   */
  function applyPreset(preset) {
    const group = getGroupFn();
    if (!group) return;

    // 1. 预设要求透明模式时自动开启全部最小侵入开关
    if (preset.transparent_mode) {
      group.transparent_model = true;
      group.passthrough_auth = true;
      group.disable_prompt_capture = true;
    }

    // 2. 合并请求体与剥离字段
    if (preset.body_overrides && Object.keys(preset.body_overrides).length > 0) {
      group.body_overrides = deepMergeObjects(group.body_overrides || {}, preset.body_overrides);
      group.body_override_disabled = false;
    }
    if (Array.isArray(preset.delete_fields) && preset.delete_fields.length > 0) {
      const current = Array.isArray(group.body_delete_fields) ? group.body_delete_fields.slice() : [];
      preset.delete_fields.forEach(function (f) {
        if (current.indexOf(f) === -1) current.push(f);
      });
      group.body_delete_fields = current;
      group.body_override_disabled = false;
    }

    // 3. 合并请求头覆写
    if (preset.header_overrides && Object.keys(preset.header_overrides).length > 0) {
      group.header_overrides = Object.assign({}, group.header_overrides || {}, preset.header_overrides);
      group.header_override_disabled = false;
    }

    // 4. 填入推荐上游地址
    if (preset.recommended_url && (!group.api_url || group.api_url.indexOf("example.com") !== -1)) {
      group.api_url = preset.recommended_url;
      if (preset.middle_route) {
        group.middle_route = preset.middle_route;
      }
    }

    renderGroup(group);
    onPresetAppliedFn(preset);
    onChangeFn();
    window.UI.showToast("已套用预设: " + preset.name + "（点击“保存并生效”立即生效）", "success");
  }

  /**
   * 同步当前编辑模式的数据到配置组对象并校验。
   * 返回：合法返回 true，否则返回 false。
   */
  function syncToGroup() {
    const group = getGroupFn();
    if (!group) return true;

    if (bodyEditMode === "visual") {
      if (!syncVisualRowsToGroup()) return false;
      renderBodyJsonText(group.body_overrides || {});
    } else {
      if (!syncJsonToGroup()) return false;
      renderBodyVisualRows(group.body_overrides || {});
    }

    group.header_overrides = collectHeaderRows();
    group.body_override_disabled = !toggleBody.checked;
    group.header_override_disabled = !toggleHeader.checked;
    return true;
  }

  function renderBodyVisualRows(bodyObj) {
    bodyVisualWrap.innerHTML = "";
    const flat = flattenBodyObject(bodyObj || {}, "");
    if (flat.length === 0) {
      const empty = document.createElement("div");
      empty.className = "empty-state";
      empty.textContent = "暂未添加请求体覆写字段，可点击上方“添加字段”或一键套用场景预设";
      bodyVisualWrap.appendChild(empty);
      return;
    }
    flat.forEach(function (item) {
      appendBodyVisualRow(item.path, item.type, item.value);
    });
  }

  function appendBodyVisualRow(path, type, value) {
    const empty = bodyVisualWrap.querySelector(".empty-state");
    if (empty) bodyVisualWrap.removeChild(empty);

    const row = document.createElement("div");
    row.className = "body-kv-row";
    row.innerHTML =
      '<input type="text" class="input mono bkv-path" placeholder="字段路径，例如 stream_options.include_usage" value="' + window.UI.escapeHtml(path) + '" />' +
      '<select class="input bkv-type">' +
        '<option value="auto">自动类型</option>' +
        '<option value="string">文本</option>' +
        '<option value="boolean">布尔</option>' +
        '<option value="number">数字</option>' +
        '<option value="json">JSON</option>' +
      "</select>" +
      '<input type="text" class="input mono bkv-val" placeholder="值，例如 true 或 {{session_id}}" value="' + window.UI.escapeHtml(value) + '" />' +
      '<button type="button" class="btn btn-sm btn-danger">移除</button>';

    const typeSel = row.querySelector(".bkv-type");
    typeSel.value = type || "auto";

    row.querySelectorAll("input, select").forEach(function (el) {
      el.addEventListener("input", function () {
        syncVisualRowsToGroup();
        onChangeFn();
      });
      el.addEventListener("change", function () {
        syncVisualRowsToGroup();
        onChangeFn();
      });
    });

    row.querySelector("button").addEventListener("click", function () {
      bodyVisualWrap.removeChild(row);
      syncVisualRowsToGroup();
      if (bodyVisualWrap.children.length === 0) {
        renderBodyVisualRows({});
      }
      onChangeFn();
    });

    bodyVisualWrap.appendChild(row);
  }

  function syncVisualRowsToGroup() {
    const group = getGroupFn();
    if (!group) return true;

    const result = {};
    const rows = bodyVisualWrap.querySelectorAll(".body-kv-row");
    for (let i = 0; i < rows.length; i++) {
      const path = rows[i].querySelector(".bkv-path").value.trim();
      const type = rows[i].querySelector(".bkv-type").value;
      const rawVal = rows[i].querySelector(".bkv-val").value;
      if (!path) continue;
      const parsedVal = parseTypedValue(type, rawVal);
      setNestedPath(result, path, parsedVal);
    }

    group.body_overrides = result;
    return true;
  }

  function parseTypedValue(type, raw) {
    const trimmed = raw.trim();
    if (type === "string") return raw;
    if (type === "boolean") return trimmed.toLowerCase() === "true";
    if (type === "number") {
      const n = Number(trimmed);
      return Number.isNaN(n) ? 0 : n;
    }
    if (type === "json") {
      try { return JSON.parse(trimmed); } catch (_) { return raw; }
    }
    // 自动类型识别：true/false、合法数字、JSON 数组或对象，其余保留文本
    if (trimmed === "true") return true;
    if (trimmed === "false") return false;
    if (trimmed === "null") return null;
    if (/^-?\d+(\.\d+)?$/.test(trimmed)) return Number(trimmed);
    if ((trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]"))) {
      try { return JSON.parse(trimmed); } catch (_) { return raw; }
    }
    return raw;
  }

  function flattenBodyObject(obj, prefix) {
    const entries = [];
    Object.keys(obj || {}).forEach(function (k) {
      const nextPath = prefix ? prefix + "." + k : k;
      const val = obj[k];
      if (isPlainObject(val) && Object.keys(val).length > 0) {
        entries.push.apply(entries, flattenBodyObject(val, nextPath));
      } else if (typeof val === "boolean") {
        entries.push({ path: nextPath, type: "boolean", value: String(val) });
      } else if (typeof val === "number") {
        entries.push({ path: nextPath, type: "number", value: String(val) });
      } else if (typeof val === "string") {
        entries.push({ path: nextPath, type: "string", value: val });
      } else {
        entries.push({ path: nextPath, type: "json", value: JSON.stringify(val) });
      }
    });
    return entries;
  }

  function setNestedPath(target, path, val) {
    const parts = path.split(".").map(function (p) { return p.trim(); }).filter(Boolean);
    if (parts.length === 0) return;
    let cur = target;
    for (let i = 0; i < parts.length - 1; i++) {
      if (!isPlainObject(cur[parts[i]])) {
        cur[parts[i]] = {};
      }
      cur = cur[parts[i]];
    }
    cur[parts[parts.length - 1]] = val;
  }

  function renderBodyJsonText(bodyObj) {
    const hasKeys = bodyObj && Object.keys(bodyObj).length > 0;
    bodyTextarea.value = hasKeys ? JSON.stringify(bodyObj, null, 2) : "{}";
    setBodyValidationState(true, "JSON 格式正常");
  }

  function syncJsonToGroup() {
    const group = getGroupFn();
    if (!group) return true;
    const raw = bodyTextarea.value.trim();
    if (!raw || raw === "{}") {
      group.body_overrides = {};
      setBodyValidationState(true, "未设置请求体覆写字段");
      return true;
    }
    try {
      const parsed = JSON.parse(raw);
      if (!isPlainObject(parsed)) {
        setBodyValidationState(false, "请求体覆写必须是 JSON 对象（以 { 开头）");
        return false;
      }
      group.body_overrides = parsed;
      setBodyValidationState(true, "JSON 格式正常");
      return true;
    } catch (err) {
      setBodyValidationState(false, "JSON 语法错误: " + err.message);
      return false;
    }
  }

  function formatBodyJson() {
    if (!syncJsonToGroup()) return;
    const g = getGroupFn();
    if (g) renderBodyJsonText(g.body_overrides || {});
  }

  function setBodyValidationState(valid, message) {
    bodyStatus.textContent = message;
    bodyStatus.className = valid ? "validation-hint" : "validation-hint error";
  }

  function addDeleteFieldFromInput() {
    const group = getGroupFn();
    if (!group) return;
    const field = inputDeleteField.value.trim();
    if (!field) return;
    const list = Array.isArray(group.body_delete_fields) ? group.body_delete_fields.slice() : [];
    if (list.indexOf(field) === -1) {
      list.push(field);
      group.body_delete_fields = list;
      renderDeleteFields(list);
      onChangeFn();
    }
    inputDeleteField.value = "";
  }

  function renderDeleteFields(fields) {
    deleteFieldsList.innerHTML = "";
    (fields || []).forEach(function (field, idx) {
      const tag = document.createElement("span");
      tag.className = "field-tag mono";
      tag.innerHTML = "<span>" + window.UI.escapeHtml(field) + '</span><button type="button" aria-label="移除">x</button>';
      tag.querySelector("button").addEventListener("click", function () {
        const group = getGroupFn();
        if (!group || !Array.isArray(group.body_delete_fields)) return;
        group.body_delete_fields.splice(idx, 1);
        renderDeleteFields(group.body_delete_fields);
        onChangeFn();
      });
      deleteFieldsList.appendChild(tag);
    });
  }

  function renderHeaderRows(headersMap) {
    headerRows.innerHTML = "";
    const keys = Object.keys(headersMap || {});
    if (keys.length === 0) {
      const empty = document.createElement("div");
      empty.className = "empty-state";
      empty.textContent = "暂无自定义请求头，可点击“添加请求头”或套用 OpenCode Go 预设";
      headerRows.appendChild(empty);
      return;
    }
    keys.forEach(function (k) {
      appendHeaderRow(k, headersMap[k]);
    });
  }

  function appendHeaderRow(key, value) {
    const empty = headerRows.querySelector(".empty-state");
    if (empty) headerRows.removeChild(empty);

    const row = document.createElement("div");
    row.className = "kv-row";
    row.innerHTML =
      '<input type="text" class="input mono kv-key" placeholder="请求头名称，例如 x-opencode-session" value="' + window.UI.escapeHtml(key) + '" />' +
      '<input type="text" class="input mono kv-val" placeholder="请求头值，支持 {{session_id}}" value="' + window.UI.escapeHtml(value) + '" />' +
      '<button type="button" class="btn btn-sm btn-danger">移除</button>';

    row.querySelectorAll("input").forEach(function (inp) {
      inp.addEventListener("input", function () {
        const g = getGroupFn();
        if (g) {
          g.header_overrides = collectHeaderRows();
          onChangeFn();
        }
      });
    });

    row.querySelector("button").addEventListener("click", function () {
      headerRows.removeChild(row);
      const g = getGroupFn();
      if (g) {
        g.header_overrides = collectHeaderRows();
        if (Object.keys(g.header_overrides).length === 0 && headerRows.children.length === 0) {
          renderHeaderRows({});
        }
        onChangeFn();
      }
    });

    headerRows.appendChild(row);
  }

  function collectHeaderRows() {
    const map = {};
    headerRows.querySelectorAll(".kv-row").forEach(function (row) {
      const k = row.querySelector(".kv-key").value.trim();
      const v = row.querySelector(".kv-val").value;
      if (k) map[k] = v;
    });
    return map;
  }

  /**
   * 在当前卡片下方原地展示覆写后的真实上游请求体与请求头。
   */
  async function runPreview() {
    if (!syncToGroup()) {
      window.UI.showToast("请先修正请求体覆写规则中的语法错误", "error");
      return;
    }
    inlinePreviewBox.classList.remove("hidden");

    let sampleBody;
    try {
      sampleBody = JSON.parse(previewSampleInput.value);
      if (!isPlainObject(sampleBody)) throw new Error("必须是 JSON 对象");
    } catch (err) {
      window.UI.showToast("模拟输入 JSON 无效: " + err.message, "error");
      return;
    }

    const cfg = getConfigFn();
    const group = getGroupFn();
    if (!cfg || !group) return;

    try {
      const res = await window.API.previewOverride({
        mapped_model_id: cfg.mapped_model_id,
        prompt_cache_bucket_id: cfg.prompt_cache_bucket_id || "",
        group: group,
        sample_body: sampleBody
      });
      const preview = res.preview;
      previewOutputBody.textContent = JSON.stringify(preview.body, null, 2);
      previewOutputHeaders.textContent = JSON.stringify(preview.headers, null, 2);
      renderPreviewSummary(preview.summary, group);
    } catch (err) {
      window.UI.showToast(err.message, "error");
    }
  }

  function renderPreviewSummary(summary, group) {
    previewSummaryBar.innerHTML = "";
    const badges = [];
    badges.push(group.transparent_model ? "模型保持透明" : "模型已覆写");
    badges.push(group.passthrough_auth ? "密钥透明透传" : "使用配置组密钥");
    if (summary && summary.body_modified) badges.push("请求体已覆写");
    if (summary && summary.deleted_fields && summary.deleted_fields.length > 0) {
      badges.push("剥离: " + summary.deleted_fields.join(", "));
    }
    if (summary && summary.applied_headers && summary.applied_headers.length > 0) {
      badges.push("注入头: " + summary.applied_headers.join(", "));
    }
    badges.forEach(function (text) {
      const span = document.createElement("span");
      span.className = "mini-badge";
      span.textContent = text;
      previewSummaryBar.appendChild(span);
    });
  }

  function deepMergeObjects(target, source) {
    const output = Object.assign({}, target);
    Object.keys(source).forEach(function (key) {
      const srcVal = source[key];
      const dstVal = output[key];
      if (isPlainObject(srcVal) && isPlainObject(dstVal)) {
        output[key] = deepMergeObjects(dstVal, srcVal);
      } else {
        output[key] = JSON.parse(JSON.stringify(srcVal));
      }
    });
    return output;
  }

  function isPlainObject(val) {
    return val !== null && typeof val === "object" && !Array.isArray(val);
  }

  return {
    init: init,
    renderGroup: renderGroup,
    renderPresets: renderPresets,
    syncToGroup: syncToGroup,
    runPreview: runPreview
  };
})();
