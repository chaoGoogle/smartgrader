@echo off
rem SmartGrader 一键启动（双击 = 启动；停止：start-dev.cmd -Stop）
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0start-dev.ps1" %*
