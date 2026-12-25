@echo off
rem =================================================================================================
rem  ViceNet 2.2.39 - uninstaller
rem
rem  Takes ViceNet out of a VIctory-based build with VISE (larp, Ignition, Vodka, ...):
rem    plugins\ViceNet.asi                      the in-game part
rem    plugins\ViceNet\                         the companion, its data and the dashboard
rem    scripts\vicenet_ui.luau, vicenet_apps.luau and their scripts\.data\*.json   written by ViceNet.asi
rem  Your settings, keys, saves, voices and prompts are kept by default: plugins\ViceNet is moved to
rem  ViceNet-backup\ViceNet-removed-<date> in the build folder (run install.bat again later and copy it back,
rem  or delete it). Answer D instead to delete everything for good.
rem  Doesn't touch VISE, the game or anything else. No admin rights, no internet.
rem
rem  Options:  uninstall.bat "D:\Games\Ignition"   use this build folder (or its bin folder)
rem            /nopause                            don't wait for a key at the end
rem =================================================================================================
setlocal EnableExtensions DisableDelayedExpansion
title ViceNet uninstaller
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
echo  ViceNet uninstaller
echo  ===================
echo.

if not defined WANT goto look
call :is_build "%WANT%" && goto found
echo  "%WANT%" has no vise_core.dll in it, in bin or in a fork folder: that isn't a build folder with VISE in it.
set "RC=1"
goto end

:look
call :is_build "%SRC%" && goto found
call :is_build "%SRC%\.." && goto found
call :is_build "%SRC%\..\.." && goto found
rem the build's own plugins\ViceNet folder (uninstall.bat run from there)
call :is_build "%SRC%\..\.." && goto found
for /f "delims=" %%P in ('powershell -NoProfile -NonInteractive -Command "Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -and (Test-Path (Join-Path (Split-Path $_.Path) 'vise_core.dll')) } | Select-Object -First 1 -ExpandProperty Path" 2^>nul') do call :is_build "%%~dpP." && goto found
echo  Looking for your build's folder (VISE's vise_core.dll)...
for %%R in ("%USERPROFILE%\Desktop" "%USERPROFILE%\Downloads" "%USERPROFILE%\Documents" "%USERPROFILE%\Games" "%USERPROFILE%\OneDrive\Desktop" "%USERPROFILE%\OneDrive\Documents") do if exist "%%~R\" if not defined ROOT call :scan "%%~R" 3
if defined ROOT goto found
for %%D in (C D E F G H) do if exist "%%D:\" if not defined ROOT call :scan "%%D:\" 2
if defined ROOT goto found

:ask
echo.
echo  Couldn't find your build's folder by itself.
echo  Drag the folder onto this window (or paste its path), then press Enter. Empty + Enter quits.
set "P="
set /p "P= Build folder: "
if not defined P goto cancelled
set "P=%P:"=%"
if not defined P goto cancelled
call :is_build "%P%" && goto found
echo  There's no vise_core.dll in "%P%" (or its bin / fork folders).
goto ask

:found
set "PD=plugins"
if exist "%VD%\vise.ini" for /f "tokens=1,* delims==" %%A in ('findstr /r /i /c:"^ *plugins_dir *=" "%VD%\vise.ini" 2^>nul') do for /f "tokens=*" %%V in ("%%B") do set "PD=%%V"
set "T=%VD%\%PD%"
set "SD=%VD%\scripts"
if not exist "%T%\ViceNet.asi" if not exist "%T%\ViceNet\" (
    echo  ViceNet isn't installed in "%T%". Nothing to remove.
    goto ask_other
)
echo  ViceNet is installed in:
echo    "%T%"
choice /c YNQ /n /m " Uninstall it from there? Y = yes, N = another folder, Q = quit: "
if errorlevel 3 goto cancelled
if errorlevel 2 goto ask
echo.
echo  Keep your settings, keys, saves, voices and prompts?
echo    K = keep them (moved to the build's ViceNet-backup folder)
echo    D = delete everything for good
choice /c KDQ /n /m " K / D / Q (quit): "
if errorlevel 3 goto cancelled
set "KEEP=1"
if errorlevel 2 set "KEEP="

:wait_game
set "RUNNING="
for /f "delims=" %%N in ('powershell -NoProfile -NonInteractive -Command "$b = (Resolve-Path -LiteralPath $env:VD).Path; Get-Process -ErrorAction SilentlyContinue | Where-Object { $_.Path -and ((Split-Path $_.Path) -eq $b) } | Select-Object -First 1 -ExpandProperty Name" 2^>nul') do set "RUNNING=%%N"
if not defined RUNNING goto stop_companion
echo.
echo  %RUNNING%.exe (the game) is running. Close it, then press a key here (or close this window to stop).
pause >nul
goto wait_game

:stop_companion
tasklist /nh /fi "imagename eq ViceNet.exe" 2>nul | find /i "ViceNet.exe" >nul || goto remove
echo  Stopping ViceNet.exe (the companion)...
taskkill /im ViceNet.exe /f >nul 2>&1
timeout /t 2 /nobreak >nul
rem its local voice and speech servers, if any are left
taskkill /im whisper-server.exe /f >nul 2>&1

:remove
if exist "%T%\ViceNet.asi" del /f /q "%T%\ViceNet.asi" || goto remove_failed
if exist "%SD%\vicenet_ui.luau" del /f /q "%SD%\vicenet_ui.luau" >nul 2>&1
if exist "%SD%\vicenet_apps.luau" del /f /q "%SD%\vicenet_apps.luau" >nul 2>&1
if exist "%SD%\lib\vicenet_phone_screen.luau" del /f /q "%SD%\lib\vicenet_phone_screen.luau" >nul 2>&1
if exist "%SD%\.data\vicenet_ui.json" del /f /q "%SD%\.data\vicenet_ui.json" >nul 2>&1
if exist "%SD%\.data\vicenet_apps.json" del /f /q "%SD%\.data\vicenet_apps.json" >nul 2>&1
if not exist "%T%\ViceNet\" goto done
if not defined KEEP goto delete_all
set "STAMP="
for /f "delims=" %%S in ('powershell -NoProfile -NonInteractive -Command "Get-Date -Format yyyy-MM-dd_HHmmss" 2^>nul') do set "STAMP=%%S"
if not defined STAMP set "STAMP=old"
set "BK=%ROOT%\ViceNet-backup"
if not exist "%BK%\" mkdir "%BK%" 2>nul
rem the program itself doesn't need keeping, only the data
if exist "%T%\ViceNet\ViceNet.exe" del /f /q "%T%\ViceNet\ViceNet.exe" >nul 2>&1
move "%T%\ViceNet" "%BK%\ViceNet-removed-%STAMP%" >nul 2>&1 || goto remove_failed
echo.
echo  Your settings, keys, saves, voices and prompts are in:
echo    "%BK%\ViceNet-removed-%STAMP%"
echo  To get them back after installing again, copy that folder's contents into plugins\ViceNet.
goto done

:delete_all
echo.
choice /c YN /n /m " Delete plugins\ViceNet with all your settings, keys, saves and voices for good? (Y/N) "
if errorlevel 2 goto keep_instead
rmdir /s /q "%T%\ViceNet" || goto remove_failed
goto done
:keep_instead
set "KEEP=1"
goto remove

:done
echo.
echo  Done: ViceNet is uninstalled from "%T%".
echo  VISE and the game are untouched. ViceNet's session logs, if you set a logs folder outside the build,
echo  are still there (delete them by hand if you want).
goto end

:ask_other
choice /c YN /n /m " Look in another folder? (Y/N) "
if errorlevel 2 goto end
goto ask

:remove_failed
echo  Couldn't remove everything: is the game or ViceNet.exe still running, or a file open somewhere?
echo  Close them and run this again.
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
