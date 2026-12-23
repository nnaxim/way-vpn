const {contextBridge, ipcRenderer} = require('electron');
contextBridge.exposeInMainWorld('nox', {
  minimize: () => ipcRenderer.send('minimize'),
  close: () => ipcRenderer.send('close'),
  readiness: () => ipcRenderer.invoke('tun-readiness'),
  setupTun: () => ipcRenderer.invoke('tun-setup'),
  profiles: () => ipcRenderer.invoke('profiles'),
  status: () => ipcRenderer.invoke('status'),
  connect: (name, tun) => ipcRenderer.invoke('connect', name, tun),
  disconnect: () => ipcRenderer.invoke('disconnect'),
  test: name => ipcRenderer.invoke('test', name),
  removeProfile: name => ipcRenderer.invoke('remove-profile', name),
  pickKey: () => ipcRenderer.invoke('pick-key'),
  provision: data => ipcRenderer.invoke('provision', data)
});
