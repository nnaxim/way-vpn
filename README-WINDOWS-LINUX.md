# Сборка NOX Windows x64 из Linux (Ubuntu 24.04)

Скрипт `scripts/linux/build-windows.sh` собирает именно этот проект в Windows x64, добавляет проверенные runtime-файлы TUN и создаёт `dist/NOX-Windows-x64.zip`.

## 1. Установить системные зависимости

```bash
sudo apt update
sudo apt install -y build-essential gcc-mingw-w64-x86-64 unzip zip curl ca-certificates
```

Установить Go **1.26 или новее** с https://go.dev/dl/ и убедиться, что `go version` показывает нужную версию.

## 2. Распаковать архив и собрать

Из корня проекта:

```bash
chmod +x scripts/linux/build-windows.sh
./scripts/linux/build-windows.sh
```

При первом запуске Go скачает модули проекта и `rsrc`, а скрипт загрузит два runtime-архива и проверит их SHA-256.

## 3. Что отправить другу

Отправить целиком:

```text
dist/NOX-Windows-x64.zip
```

Не отправлять один `NOX.exe`: рядом с ним для системного TUN нужны `runtime/tun2socks.exe` и `runtime/wintun.dll`.

## Важно

Это экспериментальная сборка. Кросс-компиляция не заменяет тест на Windows 10/11. Первый запуск и системный TUN требуют прав администратора. Не использовать для критичного трафика без проверки подключения, DNS/IPv6 и восстановления маршрутов после аварийного завершения.
