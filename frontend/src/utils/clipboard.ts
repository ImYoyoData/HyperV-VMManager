// 剪贴板工具：兼容非安全上下文（http://<内网IP>）。
//
// navigator.clipboard 只在 HTTPS 或 localhost 下可用；用户通过局域网地址
// 或内网穿透访问网页控制台时，浏览器会直接拒绝，导致“复制密码 / 复制命令”
// 这类按钮全部失效。这里在 API 不可用时退回 document.execCommand("copy")。

/** 复制文本到本机剪贴板，返回是否成功。 */
export async function copyText(text: string): Promise<boolean> {
  if (!text) return false;

  if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // 非安全上下文或被权限拒绝，继续尝试兼容方案。
    }
  }

  try {
    return legacyCopy(text);
  } catch {
    return false;
  }
}

/** 读取本机剪贴板文本；不可用时返回空字符串。 */
export async function readText(): Promise<string> {
  if (typeof navigator !== "undefined" && navigator.clipboard?.readText) {
    try {
      return await navigator.clipboard.readText();
    } catch {
      // 读取在非安全上下文下不可用，且没有可替代的同步方案。
    }
  }
  return "";
}

function legacyCopy(text: string): boolean {
  const textarea = document.createElement("textarea");
  textarea.value = text;
  // 放在视口外，避免页面滚动闪烁；不能使用 display:none，否则无法选中。
  textarea.style.position = "fixed";
  textarea.style.top = "-1000px";
  textarea.style.opacity = "0";
  textarea.setAttribute("readonly", "");
  document.body.appendChild(textarea);
  try {
    textarea.select();
    textarea.setSelectionRange(0, text.length);
    return document.execCommand("copy");
  } finally {
    document.body.removeChild(textarea);
  }
}
