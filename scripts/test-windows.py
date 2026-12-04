#!/usr/bin/env python3
"""End-to-end test of the Windows backend: drives Notepad through MCP.

Run on a Windows desktop session (the GitHub windows runner has one):
    COMPUTER_USE_BIN=path\\to\\computer-use.exe python scripts/test-windows.py
Screenshots are written to COMPUTER_USE_ARTIFACTS (default: test-results/windows).
"""
from __future__ import annotations

import base64
import json
import os
import subprocess
import sys
import time
from pathlib import Path

BIN = os.environ.get("COMPUTER_USE_BIN", "computer-use.exe")
OUT = Path(os.environ.get("COMPUTER_USE_ARTIFACTS", "test-results/windows"))
OUT.mkdir(parents=True, exist_ok=True)


class Client:
    def __init__(self) -> None:
        self.proc = subprocess.Popen([BIN], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=sys.stderr)
        self.next_id = 0
        self.shots = 0
        self.request("initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                    "clientInfo": {"name": "test-windows", "version": "0"}})
        self.send({"jsonrpc": "2.0", "method": "notifications/initialized"})

    def send(self, msg: dict) -> None:
        self.proc.stdin.write((json.dumps(msg) + "\n").encode())
        self.proc.stdin.flush()

    def request(self, method: str, params: dict) -> dict:
        self.next_id += 1
        self.send({"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params})
        line = self.proc.stdout.readline()
        if not line:
            raise RuntimeError(f"server exited during {method}")
        return json.loads(line)

    def call(self, name: str, args: dict, expect_error: bool = False) -> tuple[str, dict]:
        res = self.request("tools/call", {"name": name, "arguments": args}).get("result", {})
        text = "\n".join(c["text"] for c in res.get("content", []) if c["type"] == "text")
        for c in res.get("content", []):
            if c["type"] == "image":
                self.shots += 1
                path = OUT / f"{self.shots:02d}-{name}.png"
                path.write_bytes(base64.b64decode(c["data"]))
                print(f"  screenshot: {path}")
        is_error = bool(res.get("isError"))
        print(f"== {name} {json.dumps(args, ensure_ascii=False)} -> {'ERROR' if is_error else 'ok'}")
        if is_error != expect_error:
            print(text[:3000])
            raise AssertionError(f"{name}: expected isError={expect_error}")
        return text, res.get("structuredContent") or {}

    def close(self) -> None:
        self.proc.stdin.close()
        self.proc.wait(timeout=10)


def find(elements: list[dict], roles: set[str]) -> dict | None:
    for e in elements:
        if e.get("role") in roles:
            return e
    return None


def main() -> int:
    notepad = subprocess.Popen(["notepad.exe"])
    time.sleep(2.5)
    c = Client()
    try:
        text, data = c.call("list_apps", {})
        assert "notepad" in text.lower(), f"Notepad not listed:\n{text}"

        text, data = c.call("get_app_state", {"app": "notepad"})
        snap = data["snapshot"]
        print(f"  {snap['elementCount']} elements, window: {snap.get('windowTitle')}")
        assert snap["elementCount"] > 3, text
        assert data.get("screenshot"), "get_app_state returned no screenshot"
        editor = find(snap["elements"], {"text area", "text field"})
        assert editor, "no editable element found:\n" + text
        idx = editor["index"]

        text, data = c.call("set_value", {"app": "notepad", "element_index": idx, "value": "hola desde set_value"})
        _, data = c.call("get_app_state", {"app": "notepad"})
        value = find(data["snapshot"]["elements"], {"text area", "text field"}).get("value", "")
        assert "hola desde set_value" in value, f"set_value not applied: {value!r}"

        c.call("press_key", {"app": "notepad", "key": "End"})
        c.call("type_text", {"app": "notepad", "text": " + type_text"})
        time.sleep(0.5)
        _, data = c.call("get_app_state", {"app": "notepad"})
        value = find(data["snapshot"]["elements"], {"text area", "text field"}).get("value", "")
        assert value.endswith(" + type_text"), f"type_text not applied: {value!r}"

        # Background delivery refuses modifier chords instead of guessing...
        c.call("press_key", {"app": "notepad", "key": "ctrl+a", "delivery": "background"}, expect_error=True)
        # ...while direct delivery brings Notepad to the front and uses SendInput.
        c.call("press_key", {"app": "notepad", "key": "ctrl+a", "delivery": "direct", "restore_focus": False})
        c.call("type_text", {"app": "notepad", "text": "reemplazado", "delivery": "direct", "restore_focus": False})
        time.sleep(0.5)
        _, data = c.call("get_app_state", {"app": "notepad"})
        value = find(data["snapshot"]["elements"], {"text area", "text field"}).get("value", "")
        assert value == "reemplazado", f"direct delivery failed: {value!r}"

        text, data = c.call("list_windows", {"app": "notepad"})
        assert "notepad" in text.lower() or data, text

        c.call("click", {"app": "notepad", "element_index": 999999}, expect_error=True)
        print(f"PASS ({c.shots} screenshots in {OUT})")
        return 0
    finally:
        c.close()
        notepad.kill()


if __name__ == "__main__":
    raise SystemExit(main())
