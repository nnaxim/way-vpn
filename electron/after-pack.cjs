const {open} = require('node:fs/promises');
const {join} = require('node:path');
const {setTimeout: wait} = require('node:timers/promises');

// Windows can temporarily lock the new PE between ASAR and icon updates.
module.exports = async ({appOutDir, electronPlatformName}) => {
  if (electronPlatformName !== 'win32') return;
  const exe = join(appOutDir, 'Way.exe');
  await wait(2500);
  for (let attempt = 0; ; attempt++) {
    try {
      const file = await open(exe, 'r+');
      await file.close();
      return;
    } catch (error) {
      if (!['EBUSY', 'EPERM', 'EACCES'].includes(error.code) || attempt >= 20) throw error;
      await wait(500);
    }
  }
};
