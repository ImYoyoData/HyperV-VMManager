const listEl = document.getElementById("list");
const bannerEl = document.getElementById("banner");
const inputEl = document.getElementById("url");
const addBtn = document.getElementById("add");
const probeBtn = document.getElementById("probe");
const errorEl = document.getElementById("error");
const versionEl = document.getElementById("version");

let servers = [];
let current = "";
let results = new Map();
let busy = false;
let probed = false;

function showError(message) {
  errorEl.textContent = message || "";
}

function showBanner(message) {
  bannerEl.textContent = message;
  bannerEl.classList.remove("hidden");
}

function hideBanner() {
  bannerEl.classList.add("hidden");
}

async function api(path, options = {}) {
  const response = await fetch(path, {
    cache: "no-store",
    ...options,
    headers: {
      ...(options.body ? { "Content-Type": "application/json" } : {}),
      ...(options.headers || {}),
    },
  });
  const data = await response.json().catch(() => null);
  if (!response.ok || (data && data.ok === false)) {
    throw new Error((data && data.error) || "请求失败，请稍后重试");
  }
  return data || {};
}

function latencyNode(result) {
  const el = document.createElement("span");
  el.className = "latency";
  if (!result) {
    el.classList.add("pending");
    el.textContent = "检测中…";
    return el;
  }
  if (!result.reachable) {
    el.classList.add("bad");
    const reason = result.error || "";
    el.textContent =
      !reason || reason === "无法连接" ? "无法连接" : `无法连接（${reason}）`;
    return el;
  }
  const latency = Number(result.latencyMs) || 0;
  if (latency <= 60) el.classList.add("good");
  else if (latency <= 150) el.classList.add("mid");
  else el.classList.add("bad");
  el.textContent = `${latency} ms`;
  return el;
}

function render() {
  listEl.textContent = "";
  if (!servers.length) {
    const empty = document.createElement("div");
    empty.className = "empty";
    empty.textContent = "还没有配置服务器地址，请在下面添加。";
    listEl.appendChild(empty);
    hideBanner();
    addBtn.disabled = busy;
    probeBtn.disabled = busy || !servers.length;
    return;
  }

  for (const url of servers) {
    const row = document.createElement("div");
    row.className = "server" + (url === current ? " current" : "");

    const info = document.createElement("div");
    info.className = "info";

    const urlEl = document.createElement("div");
    urlEl.className = "url";
    urlEl.textContent = url;
    info.appendChild(urlEl);

    const meta = document.createElement("div");
    meta.className = "meta";
    meta.appendChild(latencyNode(results.get(url)));
    if (url === current) {
      const tag = document.createElement("span");
      tag.className = "tag";
      tag.textContent = "当前";
      meta.appendChild(tag);
    }
    info.appendChild(meta);
    row.appendChild(info);

    const ops = document.createElement("div");
    ops.className = "ops";

    const connect = document.createElement("button");
    connect.className = "primary";
    connect.textContent = url === current ? "重新连接" : "连接";
    connect.disabled = busy;
    connect.addEventListener("click", () => void connectTo(url));
    ops.appendChild(connect);

    const remove = document.createElement("button");
    remove.className = "danger";
    remove.textContent = "删除";
    remove.disabled = busy;
    remove.addEventListener("click", () => void removeServer(url));
    ops.appendChild(remove);

    row.appendChild(ops);
    listEl.appendChild(row);
  }

  // 所有服务器都探测完且全都不通时，明确提示重新配置。
  if (probed) {
    const anyReachable = servers.some((url) => results.get(url)?.reachable);
    if (!anyReachable) {
      showBanner("当前配置的服务器地址都无法连接，请检查地址、端口、网络或服务端是否已启动，然后重新配置。");
    } else {
      hideBanner();
    }
  }

  addBtn.disabled = busy;
  probeBtn.disabled = busy;
}

async function load() {
  try {
    const config = await api("/__shell/config");
    servers = Array.isArray(config.servers) ? config.servers.slice() : [];
    current = typeof config.current === "string" ? config.current : "";
    versionEl.textContent = config.version ? `v${config.version}` : "";

    if (new URLSearchParams(window.location.search).get("unreachable") === "1") {
      showBanner("当前配置的服务器地址都无法连接，正在重新检测，请检查地址、端口或网络。");
    }

    render();
    if (servers.length) {
      void probe(false);
    }
  } catch (err) {
    showError(String(err));
  }
}

async function probe(force) {
  if (busy || !servers.length) return;
  busy = true;
  showError("");
  render();
  try {
    const data = force
      ? await api("/__shell/probe", {
          method: "POST",
          body: JSON.stringify({ servers }),
        })
      : await api("/__shell/probe");
    results = new Map();
    for (const result of data.results || []) {
      results.set(result.url, result);
    }
    probed = true;
  } catch (err) {
    showError(String(err));
  } finally {
    busy = false;
    render();
  }
}

async function connectTo(url) {
  if (busy) return;
  busy = true;
  showError("");
  render();
  try {
    await api("/__shell/switch", {
      method: "POST",
      body: JSON.stringify({ url }),
    });
    window.location.replace("/");
  } catch (err) {
    showError(String(err));
    busy = false;
    render();
  }
}

async function saveConfig(nextServers, nextCurrent) {
  const data = await api("/__shell/config", {
    method: "POST",
    body: JSON.stringify({ servers: nextServers, current: nextCurrent }),
  });
  servers = Array.isArray(data.servers) ? data.servers.slice() : [];
  current = typeof data.current === "string" ? data.current : "";
}

async function addServer() {
  const value = inputEl.value.trim();
  if (!value) {
    showError("请输入服务器地址");
    inputEl.focus();
    return;
  }
  if (busy) return;
  busy = true;
  showError("");
  render();
  try {
    const nextServers = servers.includes(value) ? servers : servers.concat(value);
    await saveConfig(nextServers, value);
    window.location.replace("/");
  } catch (err) {
    showError(String(err));
    busy = false;
    render();
  }
}

async function removeServer(url) {
  if (busy) return;
  if (!window.confirm(`确定删除服务器地址 ${url} 吗？`)) {
    return;
  }
  busy = true;
  showError("");
  render();
  try {
    const remaining = servers.filter((item) => item !== url);
    const wasCurrent = url === current;
    await saveConfig(remaining, wasCurrent ? remaining[0] || "" : current);
    busy = false;
    if (!servers.length) {
      results = new Map();
      probed = false;
      render();
      return;
    }
    if (wasCurrent) {
      window.location.replace("/");
      return;
    }
    await probe(false);
  } catch (err) {
    showError(String(err));
    busy = false;
    render();
  }
}

addBtn.addEventListener("click", () => void addServer());
probeBtn.addEventListener("click", () => void probe(true));
inputEl.addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    void addServer();
  }
});

void load();
