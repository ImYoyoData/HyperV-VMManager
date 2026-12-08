const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("shellApi", {
  getConfig: () => ipcRenderer.invoke("shell:get-config"),
  saveUrl: (url) => ipcRenderer.invoke("shell:save-url", url),
  openExternal: (url) => ipcRenderer.invoke("shell:open-external", url),
});
