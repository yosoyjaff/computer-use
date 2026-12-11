# Agent Guide

This document is for agents and harness authors integrating `computer-use`.

For human setup instructions, start with [Installation & Integration](install.md).

## Mental Model

Computer Use is a local macOS execution layer exposed as MCP tools.

Typical loop:

1. Call `doctor` once to check permissions.
2. Call `get_app_state(app="...")` to get a numbered UI tree and screenshot.
3. Act with `click`, `scroll`, `drag`, `press_key`, `type_text`, or `set_value`.
4. Use the post-action state returned by mutation tools when present.
5. Re-query with `get_app_state` when the UI changed too much or a stale warning appears.

Do not assume element indices are stable across UI changes.

## Startup Checks

Recommended first calls:

```text
doctor
list_apps
get_virtual_cursor
```

If permissions are missing, ask the user to grant Accessibility and Screen Recording to the host process:

- Claude Code: the terminal app running Claude Code
- Codex App: Codex
- Direct binary usage: the compiled server binary or parent terminal

## Choosing Actions

Prefer the highest-level reliable action:

| Situation | Preferred Tool |
|---|---|
| Native button, menu item, row, checkbox | `click(app, element_index)` |
| Editable AX control with settable value | `set_value(app, element_index, value)` |
| Text entry in browser/Electron/WebView apps | `type_text(..., strategy="pasteboard")` |
| Keyboard shortcuts | `press_key(app, key)` |
| Weak AX app where element frame is unreliable | Coordinate fallback only after inspecting screenshot |
| Need to show a demo cursor | `set_virtual_cursor(preset="codexDemo", clear=true)` |

For CJK text, prefer pasteboard-based typing to avoid IME interference.

Keep the user's workflow intact: prefer `element_index` clicks and the default `strategy="auto"` for `type_text`, which first tries a background Accessibility insert (no key events, no clipboard, no focus change). Coordinate clicks and drags go straight to the target window. If the target app takes focus on mouse-down, focus goes back to the app the user was in. Use `delivery="direct"` only when background delivery fails, because it brings the app to the front.

## Common App Patterns

### Safari

Use keyboard shortcuts for global UI:

```text
press_key(app="Safari", key="super+l")
type_text(app="Safari", text="population of Tokyo", strategy="pasteboard")
press_key(app="Safari", key="Return")
```

Then call `get_app_state` to inspect the page.

### Notes / TextEdit

Prefer `set_value` on settable text controls. It is more reliable than keyboard simulation.

### Calculator

Use `get_app_state`, then click button elements by `element_index`. It is a good sanity test for native AX actions.

### Feishu / Lark / WeChat

Treat these as best-effort:

- AX trees may be sparse.
- Frames may be approximate.
- Some actions may need coordinate fallback.
- Do not send messages unless the user explicitly requested it.
- For public demos, only use fake contacts, fake chats, and test workspaces.

## Virtual Cursor

The desktop virtual cursor is for observation and recordings.

Useful presets:

```text
set_virtual_cursor(preset="codexDemo", clear=true)
set_virtual_cursor(mode="hybrid", style="glassPointer", show_trail=false)
set_virtual_cursor(mode="off", clear=true)
```

Expected behavior:

- It moves before pointer actions.
- It stays tied to the operated app when possible.
- It should not float above unrelated covering windows.
- It hides when the desktop session is stopped or released.

## Background Browsers (Chrome, Edge, Brave)

Chromium-based browsers ignore synthetic mouse and wheel events while they are not the
active app, and they stop painting a window that another of their own windows covers.
Computer Use works around this so agents never have to bring the browser to the front:

- `capture_window` and `get_app_state` raise a covered window inside the browser with
  AXRaise, which does not activate the app, and wait for it to repaint (`raise`, default on).
- `get_app_state` describes only the frontmost window, or `window_id`; pass `all_windows`
  for every window.
- Before any input, the window this agent claimed with `acquire_desktop` becomes the
  browser's main window (AXRaise + AXMain, still no activation), so keys land in it.
- `scroll` in a background browser goes out as arrow / Page Up / Page Down keys.
- A coordinate `click` in a background browser runs through the browser's AppleScript
  `execute javascript` on the element under the point (pointer, mouse and click events,
  plus focus). This needs View > Developer > Allow JavaScript from Apple Events. When it
  is off, the click falls back to event injection, which the page will not receive.
  The page sees `isTrusted: false` events; a few sites ignore those.

## Multiple Agents

Subagents of one client (for example several Claude Code subagents) share one server
process. Give each its own name in `acquire_desktop` and pass that same `agent` on every
later call: the session, window claims, virtual cursor and `get_app_state` element indices
are kept per agent, so two agents can work in two windows of the same app at once.
Without `agent`, a call acts for the name given to the last `acquire_desktop`.


Every MCP client runs its own Computer Use server process. Each process is one agent with its own name, its own cursor color and its own claims.

1. Give each agent its own window. In browsers and editors, open a new window first (for example `press_key(app="Safari", key="super+n")`). If two agents use different apps, each claims its own app.
2. Claim the window: `acquire_desktop(app="Safari", agent="research")`. This claims the app's frontmost window. Pass `window_id` (from `list_windows`) to choose a specific window, or `scope="app"` to claim every window of the app. In shared mode, `acquire_desktop` does not bring the app to the front unless you pass `activate=true`.
3. Work normally. If another agent owns the target, a mutating tool fails with `... is claimed by agent '<name>'`. Do not retry the same target; pick another window or wait.
4. Call `release_desktop` when done. Claims also disappear automatically when the agent process exits.

Limits to keep in mind:

- Keys and `type_text` go to the app's frontmost window. Two agents in different windows of the same app conflict when they type, so the claim check refuses keyboard input when another agent owns that frontmost window. Prefer `set_value` and element-index clicks, which target one element directly.
- `desktop_status` lists every live claim and which agent owns it.
- Set `COMPUTER_USE_AGENT=<name>` in a client's MCP config to give its agent a fixed name and cursor color. When several agents are active, each cursor shows its agent's name.

## Error Recovery

### Stale Snapshot

If you see:

```text
The user changed '<app>'. Re-query the latest state...
```

Call `get_app_state(app="...")` again and use the new element indices.

### Element Not Found

The element index came from an older snapshot or the UI changed. Re-query app state.

### App Not Found

The `app` parameter accepts app name, bundle ID, or PID. The app must be running.

### Missing Screenshot

Check Screen Recording permission. AX state may still work without screenshots, but visual fallbacks become weaker.

## Testing

Developer checks:

```bash
swift build
python3 scripts/smoke-mcp.py
python3 scripts/smoke-mcp-ndjson.py
python3 scripts/test-stale-guard.py
python3 scripts/test-multi-agent.py
```

Smoke tests verify MCP startup, tool discovery, framing compatibility, and key error surfaces. They are not full app compatibility tests.

## Safety Rules For Agents

- Do not operate apps outside the user's requested scope.
- Do not send messages, emails, payments, or irreversible actions unless explicitly instructed.
- Prefer `get_app_state` before acting in a new app.
- Use `doctor` when behavior suggests missing permissions.
- Use fake data for public demos.
- Report weak-AX limitations honestly instead of pretending coordinates are exact.
