  @echo off
  setlocal
  cd /d "%~dp0"

  .\openhijack.exe elevate serve
  set "CODE=%ERRORLEVEL%"

  if not "%CODE%"=="0" (
      echo.
      echo openhijack exited with code %CODE%
      pause
  )

  exit /b %CODE%
