@echo off
chcp 65001 >nul
cd /d "%~dp0"
python --version >nul 2>nul
if errorlevel 1 (
  echo.
  echo 未检测到 Python。请先安装 Python 3.11 或 3.12：
  echo https://www.python.org/downloads/
  echo 安装时务必勾选 "Add python.exe to PATH"，然后重新双击本脚本。
  echo.
  pause
  exit /b 1
)
echo 正在安装依赖...
python -m pip install -r requirements.txt
if errorlevel 1 (
  echo.
  echo 依赖安装失败，请检查网络或 pip 输出。
  pause
  exit /b 1
)
if not exist config.json copy config.example.json config.json >nul
echo.
echo 安装完成。请用记事本编辑 config.json（base_url / username / dry_run），然后双击 run-agent.bat。
pause
