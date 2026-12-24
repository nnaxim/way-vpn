# Сборка Way для Windows и Ubuntu

Для получения обеих версий отправь изменения в GitHub. Задания Build Way создают установщик Windows x64 и пакет Ubuntu amd64 в одном запуске. Инструкции по локальной сборке, установке и проверке находятся в [README](README.md).

Старый скрипт `scripts/linux/build-windows.sh` относится к отдельному клиенту Fyne. Основная сборка Electron для Windows запускается через `scripts/windows/build.ps1` на Windows.
