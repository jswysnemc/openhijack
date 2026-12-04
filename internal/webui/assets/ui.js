// 统一前端 UI 交互工具（Toast 通知、自定义 Modal 弹窗与通用格式化方法）
window.UI = (function () {
  const modalBackdrop = document.getElementById("modal-backdrop");
  const modalTitle = document.getElementById("modal-title");
  const modalBody = document.getElementById("modal-body");
  const modalFooter = document.getElementById("modal-footer");
  const modalCloseBtn = document.getElementById("modal-close-btn");
  const toastContainer = document.getElementById("toast-container");

  let activeResolver = null;

  /**
   * 弹出轻量 Toast 提示并在 3 秒后自动移除。
   * 传参：message 为提示文案，type 可选 info/success/error。
   */
  function showToast(message, type) {
    const el = document.createElement("div");
    el.className = "toast" + (type ? " " + type : "");
    el.textContent = message;
    toastContainer.appendChild(el);
    window.setTimeout(function () {
      if (el.parentNode) {
        el.parentNode.removeChild(el);
      }
    }, 3200);
  }

  /**
   * 关闭当前打开的自定义模态框并返回结果。
   * 传参：result 为传回给 Promise 调用方的布尔值。
   */
  function closeModal(result) {
    modalBackdrop.classList.add("hidden");
    modalBody.innerHTML = "";
    modalFooter.innerHTML = "";
    if (activeResolver) {
      const resolve = activeResolver;
      activeResolver = null;
      resolve(Boolean(result));
    }
  }

  /**
   * 弹出自定义确认弹窗，替代浏览器原生 confirm。
   * 传参：options 包含 title、message、confirmText、danger 字段。
   * 返回：用户确认返回 true，取消返回 false 的 Promise。
   */
  function confirmDialog(options) {
    return new Promise(function (resolve) {
      activeResolver = resolve;
      modalTitle.textContent = options.title || "确认操作";
      modalBody.textContent = options.message || "";
      modalFooter.innerHTML = "";

      const cancelBtn = document.createElement("button");
      cancelBtn.type = "button";
      cancelBtn.className = "btn btn-secondary btn-sm";
      cancelBtn.textContent = "取消";
      cancelBtn.addEventListener("click", function () {
        closeModal(false);
      });

      const confirmBtn = document.createElement("button");
      confirmBtn.type = "button";
      confirmBtn.className = options.danger ? "btn btn-danger btn-sm" : "btn btn-primary btn-sm";
      confirmBtn.textContent = options.confirmText || "确认";
      confirmBtn.addEventListener("click", function () {
        closeModal(true);
      });

      modalFooter.appendChild(cancelBtn);
      modalFooter.appendChild(confirmBtn);
      modalBackdrop.classList.remove("hidden");
    });
  }

  /**
   * 弹出只读详情弹窗，用于展示请求快照或完整文本。
   * 传参：title 为弹窗标题，contentNode 为 DOM 节点。
   */
  function detailDialog(title, contentNode) {
    activeResolver = null;
    modalTitle.textContent = title || "详情";
    modalBody.innerHTML = "";
    modalBody.appendChild(contentNode);
    modalFooter.innerHTML = "";

    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "btn btn-secondary btn-sm";
    closeBtn.textContent = "关闭";
    closeBtn.addEventListener("click", function () {
      closeModal(false);
    });
    modalFooter.appendChild(closeBtn);
    modalBackdrop.classList.remove("hidden");
  }

  /**
   * 安全转义 HTML 特殊字符，防止文本拼接造成注入。
   * 传参：str 为原始文本。
   * 返回：转义后的安全字符串。
   */
  function escapeHtml(str) {
    return String(str || "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  /**
   * 生成 32 位十六进制随机密钥，用于 auth_key 快速填充。
   * 返回：十六进制随机字符串。
   */
  function randomHexKey() {
    const bytes = new Uint8Array(16);
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(bytes);
    } else {
      for (let i = 0; i < bytes.length; i++) {
        bytes[i] = Math.floor(Math.random() * 256);
      }
    }
    return Array.from(bytes, function (b) {
      return b.toString(16).padStart(2, "0");
    }).join("");
  }

  modalCloseBtn.addEventListener("click", function () {
    closeModal(false);
  });
  modalBackdrop.addEventListener("click", function (ev) {
    if (ev.target === modalBackdrop) {
      closeModal(false);
    }
  });

  return {
    showToast: showToast,
    confirmDialog: confirmDialog,
    detailDialog: detailDialog,
    escapeHtml: escapeHtml,
    randomHexKey: randomHexKey
  };
})();
