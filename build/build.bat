@echo off
rem EADK SSH Bridge v5 build script (Windows)
rem Usage: build\build.bat [all^|win^|linux^|test^|clean]   default: all = windows + linux cross build
rem Output goes OUTSIDE the source repo by default: ..\..\ssh-bridge-v5_work\output
rem Override with env SBV5_OUT.
rem CGO_ENABLED=0: linux binary is pure static (no glibc / no .so), windows binary needs no DLL.
setlocal EnableExtensions EnableDelayedExpansion
set "ROOT=%~dp0.."
pushd "%ROOT%"

set "GOEXE=C:\Tools\go\bin\go.exe"
if not exist "%GOEXE%" set "GOEXE=go"

set "OUT=%~dp0..\..\ssh-bridge-v5_work\output"
if defined SBV5_OUT set "OUT=%SBV5_OUT%"

set "TARGET=%~1"
if "%TARGET%"=="" set "TARGET=all"

if /i "%TARGET%"=="clean" (
  if exist "%OUT%" rmdir /s /q "%OUT%"
  popd
  exit /b 0
)

set "CGO_ENABLED=0"
if /i "%TARGET%"=="test" (
  "%GOEXE%" test ./...
  set "RC=%ERRORLEVEL%"
  popd
  exit /b %RC%
)

for /f %%i in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss')"') do set "VER=%%i"
for /f %%i in ('powershell -NoProfile -Command "[DateTimeOffset]::UtcNow.ToUnixTimeSeconds()"') do set "EPOCH=%%i"
for /f %%i in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')"') do set "BUILDU=%%i"

set "LDFLAGS=-s -w -X ssh-bridge-v5/core/version.Version=%VER% -X ssh-bridge-v5/core/version.BuildUTC=%BUILDU% -X ssh-bridge-v5/core/version.BuildEpochRaw=%EPOCH%"
if not exist "%OUT%" mkdir "%OUT%"

if /i "%TARGET%"=="win" goto :win
if /i "%TARGET%"=="linux" goto :linux
if /i "%TARGET%"=="all" goto :win
echo Unknown target: %TARGET% (use: all^|win^|linux^|test^|clean)
popd
exit /b 2

:win
set "GOOS=windows"
set "GOARCH=amd64"
echo [build] windows/amd64 version %VER%
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\ssh_bridge_manager.exe" .\cmd\ssh_bridge_manager
if errorlevel 1 goto :fail
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\ssh_bridge_updater.exe" .\cmd\ssh_bridge_updater
if errorlevel 1 goto :fail
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\eadk-tunnel.exe" .\cmd\eadk-tunnel
if errorlevel 1 goto :fail
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\eadk-nfsd.exe" .\cmd\eadk-nfsd
if errorlevel 1 goto :fail
set "GOOS="
set "GOARCH="
rem ---- Windows 原生桌面端（MinGW Win32 C++/C，全静态链接）----
set "MINGW=C:\msys64\mingw64"
if defined SBV5_MINGW set "MINGW=%SBV5_MINGW%"
set "MINGW_MAKE=%MINGW%\bin\mingw32-make.exe"
if not exist "%MINGW_MAKE%" (
  echo [build] missing MinGW make: %MINGW_MAKE%  ^(set SBV5_MINGW if installed elsewhere^)
  goto :fail
)
set "PATH=%MINGW%\bin;C:\msys64\usr\bin;%PATH%"
set "SHX=C:/msys64/usr/bin/sh.exe"
if not exist "%SHX%" set "SHX=sh"
if exist "%OUT%\.desktop-build\desktop_version.h" del /q "%OUT%\.desktop-build\desktop_version.h"
set "OUT_FWD=%OUT:\=/%"
echo [build] windows desktop %VER%
"%GOEXE%" run .\tools\genschema
if errorlevel 1 goto :fail
"%MINGW_MAKE%" -C desktop -j2 SHELL=%SHX% OUTDIR=%OUT_FWD% SB_DESKTOP_VERSION=%VER%
if errorlevel 1 goto :fail
set "STAGE=%OUT%\.stage-win"
if exist "%STAGE%" rmdir /s /q "%STAGE%"
mkdir "%STAGE%"
copy /Y "%OUT%\ssh_bridge_manager.exe" "%STAGE%\" >nul
copy /Y "%OUT%\ssh_bridge_updater.exe" "%STAGE%\" >nul
copy /Y "%OUT%\eadk-tunnel.exe" "%STAGE%\" >nul
copy /Y "%OUT%\eadk-nfsd.exe" "%STAGE%\" >nul
copy /Y "%OUT%\ssh_bridge_desktop.exe" "%STAGE%\" >nul
"%GOEXE%" run .\tools\packrelease -dir "%STAGE%" -platform windows -arch x64 -version %VER% -out "%OUT%\ssh_bridge_manager-windows-x64-%VER%.zip"
if errorlevel 1 goto :fail
rmdir /s /q "%STAGE%"
if /i "%TARGET%"=="win" goto :ok

:linux
set "GOOS=linux"
set "GOARCH=amd64"
echo [build] linux/amd64 version %VER%
if not exist "%OUT%\linux" mkdir "%OUT%\linux"
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\linux\ssh_bridge_manager" .\cmd\ssh_bridge_manager
if errorlevel 1 goto :fail
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\linux\ssh_bridge_updater" .\cmd\ssh_bridge_updater
if errorlevel 1 goto :fail
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\linux\eadk-tunnel" .\cmd\eadk-tunnel
if errorlevel 1 goto :fail
"%GOEXE%" build -trimpath -ldflags "%LDFLAGS%" -o "%OUT%\linux\eadk-nfsd" .\cmd\eadk-nfsd
if errorlevel 1 goto :fail
set "GOOS="
set "GOARCH="
"%GOEXE%" run .\tools\checkstatic "%OUT%\linux\ssh_bridge_manager"
if errorlevel 1 goto :fail
"%GOEXE%" run .\tools\checkstatic "%OUT%\linux\ssh_bridge_updater"
if errorlevel 1 goto :fail
"%GOEXE%" run .\tools\checkstatic "%OUT%\linux\eadk-tunnel"
if errorlevel 1 goto :fail
"%GOEXE%" run .\tools\checkstatic "%OUT%\linux\eadk-nfsd"
if errorlevel 1 goto :fail
set "STAGE=%OUT%\.stage-linux"
if exist "%STAGE%" rmdir /s /q "%STAGE%"
mkdir "%STAGE%"
copy /Y "%OUT%\linux\ssh_bridge_manager" "%STAGE%\" >nul
copy /Y "%OUT%\linux\ssh_bridge_updater" "%STAGE%\" >nul
copy /Y "%OUT%\linux\eadk-tunnel" "%STAGE%\" >nul
copy /Y "%OUT%\linux\eadk-nfsd" "%STAGE%\" >nul
"%GOEXE%" run .\tools\packrelease -dir "%STAGE%" -platform linux -arch x64 -version %VER% -out "%OUT%\ssh_bridge_manager-linux-x64-%VER%.zip"
if errorlevel 1 goto :fail
rmdir /s /q "%STAGE%"

:ok
echo [build] done: version %VER%  out=%OUT%
popd
exit /b 0
:fail
echo [build] FAILED
popd
exit /b 1