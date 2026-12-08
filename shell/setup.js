const input = document.getElementById("url");
const errorEl = document.getElementById("error");
const saveBtn = document.getElementById("save");
const cancelBtn = document.getElementById("cancel");
const versionEl = document.getElementById("version");

let initialUrl = "";

async function load() {
  try {
    const config = await window.shellApi.getConfig();
    initialUrl = config && config.url ? config.url : "";
    input.value = initialUrl;
    if (config && config.version) {
      versionEl.textContent = `v${config.version}`;
    }
    if (initialUrl) {
      cancelBtn.style.display = "";
    } else {
      // 首次启动必须填写地址，取消按钮没有意义。
      cancelBtn.style.display = "none";
    }
    input.focus();
    input.select();
  } catch {
    // 读取配置失败时保留空表单。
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
    const result = await window.shellApi.saveUrl(value);
    if (!result || !result.ok) {
      errorEl.textContent = (result && result.error) || "保存失败，请检查地址";
    }
  } catch (err) {
    errorEl.textContent = String(err);
  } finally {
    saveBtn.disabled = false;
  }
}

saveBtn.addEventListener("click", () => void save());
cancelBtn.addEventListener("click", () => window.close());
input.addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    void save();
  }
});

void load();
