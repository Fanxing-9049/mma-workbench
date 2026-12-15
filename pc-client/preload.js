const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("mmaDesktop", {
  getSettings: () => ipcRenderer.invoke("settings:get"),
  testServer: (url) => ipcRenderer.invoke("server:test", url),
  connect: (url) => ipcRenderer.invoke("server:connect", url),
  saveSettings: (patch) => ipcRenderer.invoke("settings:save", patch),
  quit: () => ipcRenderer.invoke("app:quit"),
});
