@echo off
rem Publishes this repo to GitHub as a private repository.
rem Requires GitHub CLI (one-time): winget install --id GitHub.cli -e
setlocal
cd /d "%~dp0.."

where gh >nul 2>nul
if errorlevel 1 (
  echo GitHub CLI is not installed.
  echo Run: winget install --id GitHub.cli -e
  echo then start a NEW terminal and run this script again.
  pause
  exit /b 1
)

gh auth status >nul 2>nul
if errorlevel 1 (
  echo Signing in to GitHub (a browser window will open)...
  gh auth login --hostname github.com --git-protocol https --web
  if errorlevel 1 (
    echo login failed
    pause
    exit /b 1
  )
)

gh repo create claude-cage --private --source . --remote origin --push 2>nul
if errorlevel 1 (
  git remote remove origin >nul 2>nul
  git remote add origin https://github.com/uDa4a100/claude-cage.git
  git push -u origin main
)

echo.
echo Repository: https://github.com/uDa4a100/claude-cage
echo (private by default; public: gh repo edit --visibility public --accept-visibility-change-consequences)
pause
