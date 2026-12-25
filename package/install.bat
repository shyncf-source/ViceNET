@echo off
rem =================================================================================================
rem  ViceNet 2.2.40 - installer for any VIctory-based build (larp, Ignition, ...) with VISE
rem
rem  ViceNet goes into the "plugins" folder next to VISE (vise_core.dll; VISE loads every plugins\*.asi).
rem  (2.1) Wherever your build keeps VISE: a "bin" folder (larp, Ignition: bin\plugins), the build folder itself
rem  with a "plugins" folder in it (Vodka and other forks), or a fork folder inside it (vodka\bin, larp\bin...):
rem    plugins\ViceNet.asi          the in-game part (a VISE plugin)
rem    plugins\ViceNet\ViceNet.exe  the companion: AI, voices, dashboard, the in-game overlay
rem    plugins\ViceNet\gamedata     streets, vehicles, shops and places read from the game
rem  Needs VISE installed first (Install-VISE.cmd from the VISE Runner bundle).
rem  Keeps your settings, keys, saves, voices and prompts (and brings them over from an old mods\ViceNet).
rem  No admin rights. Internet only if you say yes to the local Whisper download at the end.
rem
rem  Options:  install.bat "D:\Games\Ignition"   use this build folder (or its bin folder)
rem            /nopause                          don't wait for a key at the end
rem  Installing by hand instead: see INSTALL.txt ("INSTALL BY HAND").
rem =================================================================================================
setlocal EnableExtensions DisableDelayedExpansion
title ViceNet installer
set "SRC=%~dp0"
set "SRC=%SRC:~0,-1%"
set "WANT="
set "NOPAUSE="
set "RC=0"
set "ROOT="

:args
if "%~1"=="" goto args_done
if /i "%~1"=="/nopause" set "NOPAUSE=1" & shift & goto args
set "WANT=%~1"
shift
goto args
:args_done

echo.
echo  ViceNet 2.2.40 installer (any VIctory-based build with VISE: larp, Ignition, Vodka, ...)
echo  ==============================
echo.

if not exist "%SRC%\bin\plugins\ViceNet.asi" goto no_files
if not exist "%SRC%\bin\plugins\ViceNet\ViceNet.exe" goto no_files

if not defined WANT goto look
call :is_build "%WANT%" && goto found
rem (2.1.4) no brackets in this message: inside an if-block they ended the block early and cmd quit at once
echo  "%WANT%" has no vise_core.dll in it, in bin or in a fork folder: that isn't a build folder with VISE in it.
set "RC=1"
goto end

:look

rem Extracted into the build's folder (or a folder inside it)?
call :is_build "%SRC%" && goto found
call :is_build "%SRC%\.." && goto found
call :is_build "%SRC%\..\.." && goto found

rem The game running right now: any program whose folder has VISE in it.
for /f "delims=" %%P in ('powershell -NoProfile -NonInteractive -Command "Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -and (Test-Path (Join-Path (Split-Path $_.Path) 'vise_core.dll')) } | Select-Object -First 1 -ExpandProperty Path" 2^>nul') do call :is_build "%%~dpP." && goto found

rem Common places, 3 folder levels deep, then the top of every drive, 2 levels deep.
echo  Looking for your build's folder (VISE's vise_core.dll)...
for %%R in ("%USERPROFILE%\Desktop" "%USERPROFILE%\Downloads" "%USERPROFILE%\Documents" "%USERPROFILE%\Games" "%USERPROFILE%\OneDrive\Desktop" "%USERPROFILE%\OneDrive\Documents") do if exist "%%~R\" if not defined ROOT call :scan "%%~R" 3
if defined ROOT goto found
for %%D in (C D E F G H) do if exist "%%D:\" if not defined ROOT call :scan "%%D:\" 2
if defined ROOT goto found

:ask
echo.
echo  Couldn't find your build's folder by itself.
echo  Drag the folder onto this window (or paste its path), then press Enter.
echo  It's the folder where VISE is (vise_core.dll and vise.ini, next to a "plugins" folder), or the
echo  build folder above it (with bin or vodka\bin in it). Leave it empty and press Enter to quit.
set "P="
set /p "P= Build folder: "
if not defined P goto cancelled
set "P=%P:"=%"
if not defined P goto cancelled
call :is_build "%P%" && goto found
echo  There's no vise_core.dll in "%P%" (or its bin / fork folders).
echo  Wrong folder, or VISE isn't installed in this build yet (Install-VISE.cmd from the VISE Runner bundle).
goto ask

:found
echo  VISE folder (ViceNet goes into its plugins folder):
echo    "%VD%"
choice /c YNQ /n /m " Install there? Y = yes, N = another folder, Q = quit: "
if errorlevel 3 goto cancelled
if errorlevel 2 goto ask

rem (2.1) the plugins folder VISE loads: plugins_dir in vise.ini, else "plugins", next to vise_core.dll
set "PD=plugins"
if exist "%VD%\vise.ini" for /f "tokens=1,* delims==" %%A in ('findstr /r /i /c:"^ *plugins_dir *=" "%VD%\vise.ini" 2^>nul') do for /f "tokens=*" %%V in ("%%B") do set "PD=%%V"
set "T=%VD%\%PD%"
set "OLD=%ROOT%\mods"

:wait_game
rem The game: any program running from the build's bin folder (whatever the build calls it).
set "RUNNING="
for /f "delims=" %%N in ('powershell -NoProfile -NonInteractive -Command "$b = (Resolve-Path -LiteralPath $env:VD).Path; Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -and ((Split-Path $_.Path) -eq $b) } | Select-Object -First 1 -ExpandProperty Name" 2^>nul') do set "RUNNING=%%N"
if not defined RUNNING goto wait_companion
echo.
echo  %RUNNING%.exe (the game) is running. Close it, then press a key here (or close this window to stop).
pause >nul
goto wait_game

:wait_companion
rem ViceNet.exe quits by itself when the game closes; give it a moment, then offer to stop it.
tasklist /nh /fi "imagename eq ViceNet.exe" 2>nul | find /i "ViceNet.exe" >nul || goto copy
timeout /t 3 /nobreak >nul
tasklist /nh /fi "imagename eq ViceNet.exe" 2>nul | find /i "ViceNet.exe" >nul || goto copy
echo.
echo  ViceNet.exe (the companion) is still running, so it can't be replaced.
choice /c YN /n /m " Stop it now? (Y/N) "
if errorlevel 2 goto cancelled
taskkill /im ViceNet.exe /f >nul 2>&1
timeout /t 1 /nobreak >nul

:copy
set "BK=%ROOT%\ViceNet-backup"
if not exist "%T%\ViceNet\" mkdir "%T%\ViceNet" 2>nul
rem Bring the old install's settings and data over once (config.json, keys, saves, voices, prompts...).
if exist "%T%\ViceNet\config.json" goto copy_new
if not exist "%OLD%\ViceNet\config.json" goto copy_new
echo  Bringing your settings, saves and voices over from mods\ViceNet...
xcopy /e /i /q /y "%OLD%\ViceNet" "%T%\ViceNet" >nul 2>&1 || goto copy_failed
:copy_new
rem The old ViceHook-era plugin: out of mods, so nothing loads two ViceNets.
if exist "%OLD%\ViceNet.asi" (
    if not exist "%BK%\" mkdir "%BK%" 2>nul
    move /y "%OLD%\ViceNet.asi" "%BK%\ViceNet.asi.vicehook" >nul 2>&1 && echo  Moved the old mods\ViceNet.asi to "%BK%"
)
if exist "%OLD%\HelloMenu.asi" (
    if not exist "%BK%\" mkdir "%BK%" 2>nul
    move /y "%OLD%\HelloMenu.asi" "%BK%\HelloMenu.asi" >nul 2>&1
)
if exist "%T%\ViceNet.asi" (
    if not exist "%BK%\" mkdir "%BK%" 2>nul
    copy /y "%T%\ViceNet.asi" "%BK%\ViceNet.asi.old" >nul 2>&1
)
copy /y "%SRC%\bin\plugins\ViceNet.asi" "%T%\ViceNet.asi" >nul 2>&1 || goto copy_failed
xcopy /e /i /q /y "%SRC%\bin\plugins\ViceNet" "%T%\ViceNet" >nul 2>&1 || goto copy_failed
rem the module that draws ViceNet on the game phone's display (without it ViceNet keeps its panel over the phone)
if exist "%SRC%\bin\scripts\lib\vicenet_phone_screen.luau" xcopy /i /q /y "%SRC%\bin\scripts\lib\vicenet_phone_screen.luau" "%VD%\scripts\lib" >nul 2>&1
fc /b "%SRC%\bin\plugins\ViceNet.asi" "%T%\ViceNet.asi" >nul 2>&1 || goto copy_failed
fc /b "%SRC%\bin\plugins\ViceNet\ViceNet.exe" "%T%\ViceNet\ViceNet.exe" >nul 2>&1 || goto copy_failed
echo.
echo  Done: ViceNet is installed in
echo    "%T%"
echo.
if not exist "%T%\ViceNet\whisper\models\*.bin" goto whisper_ask
dir /s /b "%T%\ViceNet\whisper\bin\whisper-server.exe" >nul 2>&1 && goto whisper_done
:whisper_ask
echo  Local speech-to-text: ViceNet can download whisper.cpp + the base.en model (about 150 MB)
echo  into plugins\ViceNet\whisper so push-to-talk works offline and free. (Also one click on the
echo  dashboard's Whisper page later.)
choice /c YN /n /m " Install the local Whisper now? (Y/N) "
if errorlevel 2 goto whisper_done
powershell -NoProfile -ExecutionPolicy Bypass -File "%SRC%\install-whisper.ps1" -ViceNetDir "%T%\ViceNet" || (echo  Whisper download failed. Try the dashboard's Whisper page, or by hand: get whisper-bin-x64.zip from
echo  github.com/ggml-org/whisper.cpp/releases/tag/v1.8.2 and unzip it into "%T%\ViceNet\whisper\bin")
:whisper_done
echo.
echo  Start the game as usual (borderless or windowed, so ViceNet's overlay shows over it).
echo  Then open http://localhost:8080 in your browser and add your OpenRouter key
echo  (Dashboard ^> API Keys). F3 in game shows the dashboard address and the keys.
echo  To uninstall: run uninstall.bat from this zip (it keeps your settings unless you say otherwise).
goto end

:no_files
echo  bin\plugins\ViceNet.asi or bin\plugins\ViceNet\ViceNet.exe isn't next to install.bat.
echo  Extract the whole zip first (right-click it, Extract All...), then run install.bat from there.
set "RC=1"
goto end

:no_vise
echo.
echo  VISE isn't installed in this build (no vise_core.dll).
echo  ViceNet is a VISE plugin. Run Install-VISE.cmd from the VISE Runner bundle first
echo  (github.com/letilav0/VISE releases), then run this again.
echo  Note: VISE replaces bin\xinput1_4.dll, so ViceHook-based mods stop loading (it keeps a backup).
echo  ViceNet needs nothing else: not ViceHook, not Kerosene.
set "RC=1"
goto end

:copy_failed
echo  Copying failed: is the game or ViceNet.exe still running, or the disk full? Close them and try again.
set "RC=1"
goto end

:cancelled
echo.
echo  Cancelled. Nothing was changed.
goto end

:end
if not defined NOPAUSE echo.
if not defined NOPAUSE pause
endlocal & exit /b %RC%


rem ---- Is %1 VISE's folder (vise_core.dll in it), or a build folder with VISE in bin or a fork folder? ----
rem (2.1) Sets VD (VISE's folder: ViceNet goes into its plugins folder) and ROOT (the build folder above it).
:is_build
if "%~1"=="" exit /b 1
set "P2=%~f1"
if "%P2:~-1%"=="\" set "P2=%P2:~0,-1%"
for %%S in ("" "\bin" "\vodka\bin" "\vodka" "\larp\bin" "\larp" "\minixs\bin" "\jaxe\bin" "\dilih\bin" "\target\release") do if exist "%P2%%%~S\vise_core.dll" (set "VD=%P2%%%~S" & goto is_build_yes)
exit /b 1
:is_build_yes
set "ROOT=%VD%"
for %%I in ("%VD%") do if /i "%%~nxI"=="bin" for %%J in ("%VD%\..") do set "ROOT=%%~fJ"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"
exit /b 0

rem ---- Search %1 for VISE (vise_core.dll here, in bin or a fork folder), %2 levels deep ----------------
:scan
if defined ROOT exit /b 0
call :is_build "%~1" && exit /b 0
if "%~2"=="0" exit /b 0
set /a SD=%~2-1
for /d %%S in ("%~1\*") do if not defined ROOT call :scan_dir "%%~fS" %SD%
exit /b 0
:scan_dir
for %%X in (AppData node_modules Kerosene-backup ViceNet-backup Windows "Program Files" "Program Files (x86)" ProgramData "$Recycle.Bin" "System Volume Information") do if /i "%~nx1"=="%%~X" exit /b 0
call :scan "%~1" %~2
exit /b 0
