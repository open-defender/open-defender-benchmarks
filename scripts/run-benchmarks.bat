@echo off
powershell.exe -NoLogo -NoProfile -File "%~dp0run-benchmarks.ps1" %*
exit /b %ERRORLEVEL%
