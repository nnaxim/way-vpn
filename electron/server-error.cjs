// execFile.message includes the whole local command. Show only CLI diagnostics.
function serverError(error) {
  if (error.killed) throw new Error('Время ожидания истекло. Проверь состояние сервера перед повторной попыткой.');
  const lines = String(error.stderr || '').split(/\r?\n/);
  const reason = lines.find(line => /^ошибка:/i.test(line))?.replace(/^ошибка:\s*/i, '');
  const rollback = lines.find(line => line.startsWith('откат требует проверки'));
  if (rollback) throw new Error(rollback);
  if (reason && /unable to authenticate|no supported methods/i.test(reason))
    throw new Error('Сервер отклонил вход по SSH. Проверь пароль root и разрешён ли вход по паролю.');
  if (reason && /connection refused|i\/o timeout/i.test(reason))
    throw new Error('Не удалось подключиться по SSH. Проверь адрес VPS и доступность SSH.');
  throw new Error(reason || 'Не удалось выполнить команду на VPS. Проверь подключение по SSH.');
}
module.exports = {serverError};
