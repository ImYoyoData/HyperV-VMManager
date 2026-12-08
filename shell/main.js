// Hyper-V 网页控制台套壳。
//
// 首次启动读取本地配置中的控制台地址；没有地址时先打开设置窗口，
// 保存后自动加载。之后每次启动都直接打开保存的地址。
// 桌面端内置 WebView2/WKWebView 无法跳过自签名 HTTPS 证书，这里使用
// Electron/Chromium 的证书错误回调，明确接受证书，方便连接自建服务器。
const { app, BrowserWindow, Menu, dialog, ipcMain, session, shell } = require("electron");
const fs = require("node:fs");
const path = require("node:path");

const APP_NAME = "Hyper-V 控制台";
const CONFIG_FILE = path.join(app.getPath("userData"), "config.json");

// 必须在 app ready 之前设置；同时下面还有 certificate-error 兜底。
app.commandLine.appendSwitch("ignore-certificate-errors");

if (process.platform === "win32") {
  app.setAppUserModelId("com.yoyodata.hyperv.console");
}

let mainWindow = null;
let setupWindow = null;

function readConfig() {
  try {
    const raw = fs.readFileSync(CONFIG_FILE, "utf8");
    const value = JSON.parse(raw);
    return value && typeof value === "object" ? value : {};
  } catch {
    return {};
  }
}

function writeConfig(value) {
  fs.mkdirSync(path.dirname(CONFIG_FILE), { recursive: true });
  fs.writeFileSync(CONFIG_FILE, JSON.stringify(value, null, 2), "utf8");
}

function normalizeUrl(input) {
  let value = String(input || "").trim();
  if (!value) return "";
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(value)) {
    value = `https://${value}`;
  }
  let parsed;
  try {
    parsed = new URL(value);
  } catch {
    return "";
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return "";
  }
  if (!parsed.hostname) return "";
  return parsed.toString();
}

function openExternal(url) {
  try {
    const parsed = new URL(url);
    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      void shell.openExternal(parsed.toString());
    }
  } catch {
    // 忽略无效链接。
  }
}

function createMainWindow(url) {
  if (mainWindow && !mainWindow.isDestroyed()) {
    void mainWindow.loadURL(url);
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
    return;
  }
  mainWindow = new BrowserWindow({
    width: 1440,
    height: 900,
    minWidth: 1024,
    minHeight: 680,
    title: APP_NAME,
    backgroundColor: "#0e1014",
    webPreferences: {
      preload: path.join(__dirname, "preload.js"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  mainWindow.loadURL(url).catch(() => {
    // 页面打不开时保留窗口，用户可以通过菜单修改地址。
  });
  mainWindow.webContents.setWindowOpenHandler(({ url: target }) => {
    openExternal(target);
    return { action: "deny" };
  });
  mainWindow.on("closed", () => {
    mainWindow = null;
  });
}

function openSetupWindow() {
  if (setupWindow && !setupWindow.isDestroyed()) {
    setupWindow.show();
    setupWindow.focus();
    return;
  }
  setupWindow = new BrowserWindow({
    width: 500,
    height: 380,
    resizable: false,
    maximizable: false,
    minimizable: false,
    title: "设置服务器地址",
    backgroundColor: "#0e1014",
    webPreferences: {
      preload: path.join(__dirname, "preload.js"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  setupWindow.setMenu(null);
  void setupWindow.loadFile(path.join(__dirname, "setup.html"));
  setupWindow.on("closed", () => {
    setupWindow = null;
    if (!mainWindow) app.quit();
  });
}

function buildMenu() {
  const isMac = process.platform === "darwin";
  const template = [
    ...(isMac ? [{ role: "appMenu" }] : []),
    {
      label: "服务器",
      submenu: [
        { label: "更改服务器地址…", click: () => openSetupWindow() },
        {
          label: "重新加载",
          accelerator: "CmdOrCtrl+R",
          click: () => mainWindow?.reload(),
        },
        {
          label: "在系统浏览器中打开",
          click: () => {
            if (mainWindow) openExternal(mainWindow.webContents.getURL());
          },
        },
        { type: "separator" },
        { role: "quit", label: "退出" },
      ],
    },
    { role: "editMenu", label: "编辑" },
    {
      label: "视图",
      submenu: [
        { role: "toggleDevTools", label: "开发者工具" },
        { role: "togglefullscreen", label: "全屏" },
        { role: "zoomIn" },
        { role: "zoomOut" },
        { role: "resetZoom" },
      ],
    },
  ];
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

ipcMain.handle("shell:get-config", () => ({
  url: readConfig().url || "",
  version: app.getVersion(),
}));

ipcMain.handle("shell:save-url", (event, rawUrl) => {
  const url = normalizeUrl(rawUrl);
  if (!url) {
    return { ok: false, error: "请输入有效的 http:// 或 https:// 地址，例如 https://vmm.example.com:17890" };
  }
  writeConfig({ url });
  if (setupWindow && !setupWindow.isDestroyed()) setupWindow.close();
  createMainWindow(url);
  return { ok: true, url };
});

ipcMain.handle("shell:open-external", (event, url) => {
  openExternal(String(url || ""));
});

// 自签名证书：明确接受。只用于连接用户自己管理的控制台。
app.on("certificate-error", (event, webContents, url, error, certificate, callback) => {
  event.preventDefault();
  callback(true);
});

if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on("second-instance", () => {
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore();
      mainWindow.show();
      mainWindow.focus();
    } else {
      openSetupWindow();
    }
  });

  app.whenReady().then(() => {
    // 网页控制台需要剪贴板、全屏等能力，只放行这些明确需要的权限。
    session.defaultSession.setPermissionRequestHandler((webContents, permission, callback) => {
      const allowed = new Set([
        "clipboard-read",
        "clipboard-sanitized-write",
        "fullscreen",
        "notifications",
      ]);
      callback(allowed.has(permission));
    });

    buildMenu();

    const config = readConfig();
    const url = normalizeUrl(config.url);
    if (url) {
      createMainWindow(url);
    } else {
      openSetupWindow();
    }

    app.on("activate", () => {
      if (!mainWindow && !setupWindow) {
        const saved = normalizeUrl(readConfig().url);
        if (saved) createMainWindow(saved);
        else openSetupWindow();
      }
    });
  });

  app.on("window-all-closed", () => {
    if (process.platform !== "darwin") app.quit();
  });
}

// 避免未处理的异常让窗口直接卡死；把错误显示出来。
process.on("uncaughtException", (error) => {
  try {
    dialog.showErrorBox(APP_NAME, String(error && error.stack ? error.stack : error));
  } catch {
    // 忽略。
  }
});
