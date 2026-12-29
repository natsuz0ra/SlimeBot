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
  openFile: filePath => ipcRenderer.invoke('desktop:open-file', filePath),
  revealFile: filePath => ipcRenderer.invoke('desktop:reveal-file', filePath),
  updateCheck: (force = false) => ipcRenderer.invoke('desktop:update-check', force),
  updateJob: () => ipcRenderer.invoke('desktop:update-job'),
  updateApply: installTarget => ipcRenderer.invoke('desktop:update-apply', installTarget),
  cli: Object.freeze({
    status: () => ipcRenderer.invoke('desktop:cli-status'),
    install: () => ipcRenderer.invoke('desktop:cli-install'),
    uninstall: () => ipcRenderer.invoke('desktop:cli-uninstall'),
  }),
  chooseWorkingDirectory: currentPath => ipcRenderer.invoke('desktop:choose-working-directory', currentPath),
  openWorkspacePermissionSettings: () => ipcRenderer.invoke('desktop:workspace-permission-settings'),
  notify: payload => ipcRenderer.invoke('desktop:notify', payload),
  onFocusSession: callback => {
    const listener = (_event, target) => callback(target)
    ipcRenderer.on('desktop:focus-session', listener)
    return () => ipcRenderer.removeListener('desktop:focus-session', listener)
  },
  writeClipboard: text => ipcRenderer.invoke('desktop:write-clipboard', text),
  paste: () => ipcRenderer.invoke('desktop:paste'),
  browser: Object.freeze({
    state: id => ipcRenderer.invoke('desktop:browser-state', id),
    setBounds: (id, bounds) => ipcRenderer.invoke('desktop:browser-bounds', id, bounds),
    action: (id, action, value) => ipcRenderer.invoke('desktop:browser-action', id, action, value),
    close: id => ipcRenderer.invoke('desktop:browser-close', id),
    adoptDraft: id => ipcRenderer.invoke('desktop:browser-adopt-draft', id),
    onReveal: callback => {
      const listener = (_event, id, size) => callback(id, size)
      ipcRenderer.on('desktop:browser-reveal', listener)
      return () => ipcRenderer.removeListener('desktop:browser-reveal', listener)
    },
    onState: callback => {
      const listener = (_event, id, state) => callback(id, state)
      ipcRenderer.on('desktop:browser-state', listener)
      return () => ipcRenderer.removeListener('desktop:browser-state', listener)
    },
  }),
  speech: Object.freeze({
    catalog: () => ipcRenderer.invoke('desktop:speech-catalog'),
    devices: () => ipcRenderer.invoke('desktop:speech-devices'),
    diagnostics: () => ipcRenderer.invoke('desktop:speech-diagnostics'),
    configure: options => ipcRenderer.invoke('desktop:speech-configure', options),
    download: id => ipcRenderer.invoke('desktop:speech-download', id),
    cancelDownload: id => ipcRenderer.invoke('desktop:speech-cancel-download', id),
    link: (id, directory) => ipcRenderer.invoke('desktop:speech-link', id, directory),
    delete: id => ipcRenderer.invoke('desktop:speech-delete', id),
    begin: (id, options) => ipcRenderer.invoke('desktop:speech-begin', id, options),
    feed: (id, pcm) => ipcRenderer.invoke('desktop:speech-feed', id, pcm),
    finish: id => ipcRenderer.invoke('desktop:speech-finish', id),
    cancel: id => ipcRenderer.invoke('desktop:speech-cancel', id),
    onModelChanged: callback => {
      const listener = (_event, id) => callback(id)
      ipcRenderer.on('desktop:speech-model-changed', listener)
      return () => ipcRenderer.removeListener('desktop:speech-model-changed', listener)
    },
  }),
  getPanelWidth: key => ipcRenderer.invoke('desktop:get-panel-width', key),
  setPanelWidth: (key, width) => ipcRenderer.invoke('desktop:set-panel-width', key, width),
  getCollapsedSidebarGroups: () => ipcRenderer.invoke('desktop:get-collapsed-sidebar-groups'),
  setCollapsedSidebarGroups: groups => ipcRenderer.invoke('desktop:set-collapsed-sidebar-groups', groups),
  getCloseBehavior: () => ipcRenderer.invoke('desktop:get-close-behavior'),
  setCloseBehavior: behavior => ipcRenderer.invoke('desktop:set-close-behavior', behavior),
  respondClose: payload => ipcRenderer.invoke('desktop:respond-close', payload),
  onCloseRequested: callback => {
    const listener = () => callback()
    ipcRenderer.on('desktop:close-requested', listener)
    return () => ipcRenderer.removeListener('desktop:close-requested', listener)
  },
  onAppClosing: callback => {
    const listener = () => callback()
    ipcRenderer.on('desktop:app-closing', listener)
    return () => ipcRenderer.removeListener('desktop:app-closing', listener)
  },
  onAppClosingCancelled: callback => {
    const listener = (_event, error) => callback(error)
    ipcRenderer.on('desktop:app-closing-cancelled', listener)
    return () => ipcRenderer.removeListener('desktop:app-closing-cancelled', listener)
  },
}))
