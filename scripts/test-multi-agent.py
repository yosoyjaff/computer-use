#!/usr/bin/env python3
"""Two agents (two server processes) must not act on each other's claims.

Agent alpha claims the test app; agent beta's press_key on it must be refused,
and allowed again once alpha exits (its flock-backed claim disappears).
Only sends Escape to the test app, which is harmless.
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

TEST_APP = os.environ.get("COMPUTER_USE_TEST_APP", "Finder")


class Agent:
    def __init__(self, server: Path, name: str) -> None:
        env = dict(os.environ, COMPUTER_USE_AGENT=name)
        self.proc = subprocess.Popen(
            [str(server)], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL, env=env,
        )
        self.next_id = 0
        self.request("initialize", {
            "protocolVersion": "2025-11-25", "capabilities": {},
            "clientInfo": {"name": f"multi-agent-{name}", "version": "1.0.0"},
        })
        self.notify("notifications/initialized")

    def notify(self, method: str) -> None:
        self._send({"jsonrpc": "2.0", "method": method})

    def request(self, method: str, params: dict) -> dict:
        self.next_id += 1
        self._send({"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params})
        while True:
            line = self.proc.stdout.readline()
            if not line:
                raise RuntimeError("server exited")
            message = json.loads(line)
            if message.get("id") == self.next_id:
                return message

    def call(self, tool: str, **arguments) -> tuple[bool, str]:
        response = self.request("tools/call", {"name": tool, "arguments": arguments})
        if "error" in response:
            return True, json.dumps(response["error"])
        result = response["result"]
        text = "\n".join(c.get("text", "") for c in result.get("content", []) if c.get("type") == "text")
        return bool(result.get("isError")), text

    def _send(self, payload: dict) -> None:
        self.proc.stdin.write(json.dumps(payload).encode() + b"\n")
        self.proc.stdin.flush()

    def close(self) -> None:
        self.proc.kill()
        self.proc.wait()


def expect(condition: bool, label: str, detail: str = "") -> bool:
    print(f"{'PASS' if condition else 'FAIL'}: {label}")
    if not condition and detail:
        print(f"  {detail}")
    return condition


def main() -> int:
    root = Path(__file__).resolve().parents[1]
    server = Path(os.environ.get("COMPUTER_USE_BIN") or root / ".build" / "debug" / "computer-use")
    if not server.exists():
        print("Build first: swift build", file=sys.stderr)
        return 1

    alpha, beta = Agent(server, "alpha"), Agent(server, "beta")
    ok = True
    try:
        is_error, text = alpha.call("acquire_desktop", app=TEST_APP, scope="app")
        ok &= expect(not is_error and "alpha" in text, "alpha claims the app", text)

        is_error, text = beta.call("press_key", app=TEST_APP, key="Escape")
        ok &= expect(is_error and "alpha" in text, "beta is refused while alpha holds the claim", text)

        is_error, text = beta.call("desktop_status")
        ok &= expect("alpha" in text, "desktop_status lists alpha's claim", text)

        is_error, text = beta.call("acquire_desktop", app=TEST_APP, scope="app")
        ok &= expect(is_error, "beta cannot claim the same app", text)

        alpha.close()

        is_error, text = beta.call("acquire_desktop", app=TEST_APP, scope="app")
        ok &= expect(not is_error, "beta can claim it after alpha exits", text)

        beta.call("release_desktop")
    finally:
        alpha.close()
        beta.close()

    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
