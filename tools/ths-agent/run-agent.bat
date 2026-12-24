@echo off
chcp 65001 >nul
cd /d "%~dp0"
if not exist config.json copy config.example.json config.json >nul
echo 启动观澜 Windows 同花顺半自动 Agent（关闭窗口或 Ctrl+C 停止）...
python agent.py --config config.json
echo.
echo Agent 已退出。
pause
