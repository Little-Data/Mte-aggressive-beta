@echo off
setlocal
"%~dp0..\MTE(pre beta).exe" --mte-cli %*
exit /b %ERRORLEVEL%
