const {contextBridge, ipcRenderer} = require('electron');
contextBridge.exposeInMainWorld('nox', {
  minimize: () => ipcRenderer.send('minimize'),
  close: () => ipcRenderer.send('close'),
  readiness: () => ipcRenderer.invoke('tun-readiness'),
  profiles: () => ipcRenderer.invoke('profiles'),
  status: () => ipcRenderer.invoke('status'),
  connect: name => ipcRenderer.invoke('connect', name),
  disconnect: () => ipcRenderer.invoke('disconnect'),
  test: name => ipcRenderer.invoke('test', name),
  removeProfile: name => ipcRenderer.invoke('remove-profile', name),
  pickKey: () => ipcRenderer.invoke('pick-key'),
  provision: data => ipcRenderer.invoke('provision', data)
});
