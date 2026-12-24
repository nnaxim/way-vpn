# Way VPN

Клиент Go + Electron для Windows x64 и Ubuntu amd64. Одна кнопка запускает подключение к серверу и системный TUN. Установку и обновление сервера Linux x86_64 через SSH можно выполнить с обеих платформ.

## Сборка в GitHub Actions

После push в любую ветку запускается [Build Way](../../actions/workflows/desktop.yml). Для ручного запуска выбери **Actions → Build Way → Run workflow**. Дополнительные секреты для сборки не нужны.

Из PowerShell в папке проекта можно отправить изменения в main следующими командами.

```powershell
git status --short
git add .github/workflows/desktop.yml cmd/nox daemon/daemon.go desktop/main.go electron go.mod go.sum licenses scripts/linux/build-deb.py scripts/windows tunnel README.md ELECTRON.md README-WINDOWS.txt README-WINDOWS-LINUX.md
git diff --cached --stat
git commit -m "Port Way to Windows, require TUN and build Windows and Ubuntu packages"
git push origin main
```

На странице завершённого запуска в **Artifacts** доступны два файла. Папки bin, dist и node_modules в репозиторий не входят. Публикация релиза не выполняется.

## Установка

**Windows 10/11 x64.** Запусти `Way-Windows-x64.exe`. Установка общая для компьютера. Пакет содержит Wintun, tun2socks, клиент Windows и Linux-бинарник для VPS. Установщик без цифровой подписи. Для активации сети при подключении подтверди UAC для nox.exe.

**Ubuntu 24.04 amd64.** В папке загрузки выполни `sudo apt install ./Way-Ubuntu-amd64.deb`. Запусти Way VPN из меню приложений от обычного пользователя. В пакете есть tun2socks. Для подключения нужны /dev/net/tun и графический агент Polkit.

Открой вкладку **Серверы**, добавь VPS или обнови существующий. Проверь отпечаток SSH по данным провайдера. Подробнее в [инструкции](ELECTRON.md).

## Локальная сборка

Нужны Go 1.26 и доступ к сети. Для Windows также нужны Node.js 24 и npm, для Ubuntu нужен Python 3.10 или новее. Команды выполняются из корня проекта.

```powershell
.\scripts\windows\build.ps1
node scripts/windows/smoke.cjs
```

```sh
python3 scripts/linux/build-deb.py
```

Сборки сохраняются в `dist/`. Контрольные суммы скачиваемых компонентов проверяются при сборке.

## Проверка подключения

1. Убедись, что на компьютере свободен 127.0.0.1:1080. Отключи другой VPN при конфликте маршрутов.
2. Выбери сервер и нажми кнопку питания. Дождись подтверждения системы и статуса «Подключено».
3. В Windows проверь `Get-NetRoute -InterfaceAlias Way`. На Ubuntu выполни `ip route show dev nox0`. Проверь доступ к сайтам, внешний IP, DNS и IPv6 в своей сети.
4. Отключись. Убедись, что маршруты Way исчезли и обычный доступ в сеть восстановился.

При отказе в правах приложение прерывает подключение. Если tun2socks завершится, клиент останавливает локальный прокси. Отдельного kill switch нет. Системный TUN сам по себе не гарантирует блокировку трафика после обрыва или защиту от утечек DNS. Команда CLI `nox client` остаётся отдельным способом запуска локального прокси.
