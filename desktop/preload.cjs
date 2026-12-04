const { contextBridge, ipcRenderer, webUtils } = require('electron')

contextBridge.exposeInMainWorld('slimebotDesktop', Object.freeze({
  platform: process.platform,
  setTitleBarTheme: theme => ipcRenderer.invoke('desktop:set-titlebar-theme', theme),
  openPath: directory => ipcRenderer.invoke('desktop:open-path', directory),
  getPathForFile: file => {
    try {
      return webUtils.getPathForFile(file) || ''
    } catch {
      return ''
    }
  },
  isEditorAvailable: () => ipcRenderer.invoke('desktop:editor-available'),
  openInEditor: directory => ipcRenderer.invoke('desktop:open-in-editor', directory),
  openFileInEditor: (filePath, line) => ipcRenderer.invoke('desktop:open-file-in-editor', filePath, line),
  revealFile: filePath => ipcRenderer.invoke('desktop:reveal-file', filePath),
  updateCheck: (force = false) => ipcRenderer.invoke('desktop:update-check', force),
  updateJob: () => ipcRenderer.invoke('desktop:update-job'),
  updateApply: () => ipcRenderer.invoke('desktop:update-apply'),
  chooseWorkingDirectory: currentPath => ipcRenderer.invoke('desktop:choose-working-directory', currentPath),
  notify: body => ipcRenderer.invoke('desktop:notify', { body }),
  writeClipboard: text => ipcRenderer.invoke('desktop:write-clipboard', text),
  getCloseBehavior: () => ipcRenderer.invoke('desktop:get-close-behavior'),
  setCloseBehavior: behavior => ipcRenderer.invoke('desktop:set-close-behavior', behavior),
  respondClose: payload => ipcRenderer.invoke('desktop:respond-close', payload),
  onCloseRequested: callback => {
    const listener = () => callback()
    ipcRenderer.on('desktop:close-requested', listener)
    return () => ipcRenderer.removeListener('desktop:close-requested', listener)
  },
}))
