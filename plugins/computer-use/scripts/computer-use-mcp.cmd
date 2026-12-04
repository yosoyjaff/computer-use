@echo off
rem Windows launcher for the Computer Use MCP server. Claude Code runs
rem scripts\computer-use-mcp; Windows picks this .cmd through PATHEXT.
setlocal
set "CU_BIN="
for /f "usebackq delims=" %%B in (`powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0computer-use-mcp.ps1"`) do set "CU_BIN=%%B"
if not defined CU_BIN exit /b 1
"%CU_BIN%" %*
