<p align="center">
  <img src="docs/assets/logo.svg" alt="Computer Use logo" width="128" height="128">
</p>

<h1 align="center">Computer Use</h1>

<p align="center">
  <strong>Let AI agents operate real Mac apps in the background — without taking over your mouse.</strong>
</p>

<p align="center">
  <a href="docs/install.md"><img alt="Platform" src="https://img.shields.io/badge/platform-macOS%2013%2B-black"></a>
  <a href="Package.swift"><img alt="Swift" src="https://img.shields.io/badge/Swift-5.9%2B-orange"></a>
  <a href="docs/install.md#mcp-integration"><img alt="MCP" src="https://img.shields.io/badge/MCP-stdio-blue"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-green"></a>
  <img alt="Status" src="https://img.shields.io/badge/status-0.1.0--alpha-lightgrey">
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#tools">Tools</a> ·
  <a href="#security-model">Security</a> ·
  <a href="#compatibility">Compatibility</a> ·
  <a href="docs/agent-guide.md">Agent guide</a> ·
  <a href="README.zh-CN.md">中文</a>
</p>

---

**Computer Use** is a native Swift [MCP](https://modelcontextprotocol.io) server for macOS. It gives Claude Code, Codex, Cursor or any stdio MCP client the ability to **see and drive real desktop apps** through the Accessibility API and window screenshots.

The agent works in its own lane: it clicks, types and scrolls through Accessibility and per-process events, so your real cursor and keyboard stay yours. A virtual cursor overlay shows what the agent is doing.

- **Local-first** — no cloud desktop, no network calls, no third-party dependencies.
- **Semantic + visual** — returns the AX element tree *and* a screenshot after every action, so the agent can keep going without re-snapshotting.
- **Drop-in** — one binary, speaks both NDJSON and `Content-Length` MCP framing.

> Not affiliated with Anthropic, OpenAI or Apple.

## Demos

| Native apps | Background cross-app work | WebView-heavy apps |
|---|---|---|
| ![Calculator demo](docs/assets/demo-calculator.gif) | ![Safari and Notes demo](docs/assets/demo-background-safari-notes.gif) | ![Feishu/Lark demo](docs/assets/demo-feishu-lark.gif) |
| Click and read native apps through Accessibility. | The agent works in Safari and Notes while you keep using the Mac. | Mixed AX and coordinate fallbacks for apps with sparse accessibility. |

## How it works

```mermaid
flowchart LR
    A["MCP client<br/>Claude Code · Codex · Cursor"] -- "stdio (NDJSON / Content-Length)" --> B["computer-use<br/>MCP server"]
    B --> C["Accessibility<br/>AX tree & actions"]
    B --> D["ScreenCaptureKit<br/>window screenshots"]
    B --> E["CGEvent<br/>per-process input"]
    C & D & E --> F["Real macOS apps"]
    B -. "virtual cursor overlay" .-> F
```

## Quick start

### Claude Code plugin (macOS, Linux and Windows)

No clone needed. Inside Claude Code:

```
/plugin install computer-use --marketplace yosoyjaff/computer-use
```

On older Claude Code versions, add the marketplace first:

```
/plugin marketplace add yosoyjaff/computer-use
/plugin install computer-use@computer-use
```

Or from a terminal:

```bash
claude plugin marketplace add yosoyjaff/computer-use
claude plugin install computer-use@computer-use
```

Restart Claude Code and check that `computer-use` shows up in `/mcp`. On first use the plugin downloads the binary for your OS and CPU from the [latest release](https://github.com/yosoyjaff/computer-use/releases), verifies its SHA-256 and caches it.

| Platform | Status | Notes |
|---|---|---|
| macOS 13+ | ✅ | Universal binary (Apple silicon and Intel). Grant Accessibility and Screen Recording when asked. |
| Linux (GNOME Wayland, X11) | ✅ | amd64 and arm64. Needs `gstreamer1-plugin-pipewire` for silent screenshots and `wl-clipboard` or `xclip` for pasting text. |
| Windows 10/11 | ✅ | amd64 and arm64, UI Automation. Classic Win32 apps take background input; UWP, Chromium and Electron apps may need `delivery: "direct"`. |

Update with `/plugin update computer-use@computer-use`; uninstall with `/plugin uninstall computer-use@computer-use`.

### From source

**Requirements:** macOS 13+, Swift 5.9+ (Xcode 15+). Linux: Go 1.26+ (`cd go && go build ./cmd/computer-use`).

```bash
git clone https://github.com/yosoyjaff/computer-use.git computer-use
cd computer-use
swift build -c release
```

Register it with your agent:

```bash
# Claude Code
claude mcp add computer-use -- "$PWD/.build/release/computer-use"
```

```json
// Codex, Cursor or any stdio MCP client
{
  "mcpServers": {
    "computer-use": { "command": "/absolute/path/to/computer-use/.build/release/computer-use" }
  }
}
```

Then grant **Accessibility** and **Screen Recording** to the *host process* (your terminal app for Claude Code, Codex itself, etc.) in **System Settings → Privacy & Security**, and check with:

```bash
swift run computer-use-cli doctor --prompt
```

Full setup, the Codex plugin and troubleshooting: [docs/install.md](docs/install.md).

## Tools

The server exposes 23 MCP tools:

| Group | Tools |
|---|---|
| Discover | `doctor`, `list_apps`, `list_windows`, `get_app_state`, `find_ui_element`, `capture_window` |
| Act | `click`, `drag`, `scroll`, `type_text`, `press_key`, `set_value`, `press_element`, `perform_action`, `perform_secondary_action` |
| Session | `acquire_desktop`, `desktop_status`, `release_desktop`, `stop` |
| Cursor | `get_virtual_cursor`, `set_virtual_cursor` |
| Safety | `get_allowlist`, `set_allowlist` |

A typical loop is `get_app_state` → act on an element index → read the post-action state returned by the tool. Usage rules and recovery patterns live in the [Agent guide](docs/agent-guide.md).

## Security model

This tool can **see your screen and control your apps**. Treat it like giving an agent your keyboard.

- Permissions are granted to the host process, so anything running in that terminal inherits them.
- **By default every app is allowed** (`allowAll`). Restrict it with an allowlist at `~/.config/computer-use/allowlist.json` (or `$XDG_CONFIG_HOME`):

  ```json
  {
    "mode": "allowlistOnly",
    "allowedBundleIDs": ["com.apple.Safari", "com.apple.Notes"],
    "deniedBundleIDs": ["com.apple.keychainaccess", "com.apple.systempreferences"]
  }
  ```

- The agent can change this list itself through `set_allowlist` (and save it with `persist: true`). For a hard limit, deny that tool in your MCP client's permissions.
- No network access: screenshots and AX data only go back to the MCP client over stdio.
- Writes only to `~/Library/Caches`, the allowlist file, and `/tmp/computer-use-mcp-handshake.log` when `COMPUTER_USE_MCP_DEBUG=1` (the CLI also writes screenshots where you pass `--output`).
- Build from source and pin a commit; there are no prebuilt binaries.

## Compatibility

| Tier | Apps | Behavior |
|---|---|---|
| Stable | Safari, Notes, TextEdit, Calculator, Finder, System Settings | Full AX tree, screenshots, semantic clicks, `set_value` |
| Limited | Chrome, Edge, VS Code, Slack, Cursor | Partial AX, coordinate fallback, pasteboard-based typing |
| Best-effort | WeChat, Feishu/Lark, custom-drawn or WebView-heavy UIs | Sparse AX, more fallback logic |

Details: [docs/compatibility.md](docs/compatibility.md).

## Development

```text
Sources/
  ComputerUseMCP/            MCP server: tool schemas and request handling
  ComputerUseCore/           Accessibility, capture, input, virtual cursor, allowlist
  ComputerUseCLI/            Debug CLI
  ComputerUseOverlayHelper/  Legacy overlay helper
plugins/computer-use/       Codex plugin scaffold
scripts/                            MCP smoke tests
```

```bash
swift build
python3 scripts/smoke-mcp.py          # Content-Length framing
python3 scripts/smoke-mcp-ndjson.py   # NDJSON framing
python3 scripts/test-stale-guard.py
```

More: [Testing](docs/testing.md) · [Demos](docs/demos.md) · [Codex trace kit](docs/codex-native-trace-kit.md) · [Roadmap](ROADMAP.md)

## Credits

Computer Use is maintained by **yosoyjaff**. It is a fork of [OpenCodexLabs/open-codex-computer-use](https://github.com/OpenCodexLabs/open-codex-computer-use) (originally *Open Claudex Computer Use*), whose original code remains under its MIT copyright notice. Related projects: [trycua/cua](https://github.com/trycua/cua), [browser-use/macOS-use](https://github.com/browser-use/macOS-use).

## License

[MIT](LICENSE) © 2026 yosoyjaff. Fork of open-codex-computer-use © 2026 OpenClaudex.
