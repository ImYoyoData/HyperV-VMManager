const input = document.getElementById("url");
const errorEl = document.getElementById("error");
const saveBtn = document.getElementById("save");
const cancelBtn = document.getElementById("cancel");
const versionEl = document.getElementById("version");

async function load() {
  try {
    const response = await fetch("/__shell/config", { cache: "no-store" });
    const config = await response.json();
    const initialUrl = config && config.url ? config.url : "";
    input.value = initialUrl;
    if (config && config.version) {
      versionEl.textContent = `v${config.version}`;
    }
    // 首次启动必须填写地址，取消按钮没有意义。
    cancelBtn.style.display = initialUrl ? "" : "none";
    input.focus();
    input.select();
  } catch {
    cancelBtn.style.display = "none";
    input.focus();
  }
}

async function save() {
  const value = input.value.trim();
  if (!value) {
    errorEl.textContent = "请输入服务器地址";
    return;
  }
  saveBtn.disabled = true;
  errorEl.textContent = "";
  try {
    const response = await fetch("/__shell/config", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url: value }),
    });
    const result = await response.json().catch(() => null);
    if (!response.ok || !result || !result.ok) {
      errorEl.textContent = (result && result.error) || "保存失败，请检查地址";
      return;
    }
    window.location.replace("/");
  } catch (err) {
    errorEl.textContent = String(err);
  } finally {
    saveBtn.disabled = false;
  }
}

saveBtn.addEventListener("click", () => void save());
cancelBtn.addEventListener("click", () => window.location.replace("/"));
input.addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    void save();
  }
});

void load();
