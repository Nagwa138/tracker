# tracker

A Go CLI for Windows that automatically detects which project you're working on across every app you use — editor, terminal, browser, AI chat clients — and tracks time per project without any manual switching.

No rules file. No workspace registration. It learns project names from VS Code window titles the moment you open a folder, then matches those names across every other window you focus — the terminal CWD, the GitHub tab, the Claude/ChatGPT chat about that project.

---

## Features

- **Zero-config project detection.** Learns from VS Code titles automatically; cross-matches against terminals, browsers, chat apps.
- **Idle-aware.** Stops counting after 2 minutes of no keyboard/mouse input.
- **Cross-app attribution.** Working on `first_app` in VS Code + terminal + Claude chat + GitHub tabs → all credited to `first_app`.
- **Per-day data files.** `%APPDATA%\tracker\YYYY-MM-DD.json`.
- **Manual overrides.** Add aliases for projects that don't match cleanly (`tracker project add smart-locker IMBox "Smart Locker"`).
- **Single static `.exe`.** ~3 MB, no runtime dependencies.

---

## Install

### Build from source

```powershell
git clone https://github.com/Nagwa138/tracker.git
cd tracker
go build -o tracker.exe .
```

Requires Go 1.21 or newer. The binary is Windows-only (uses `user32.dll` / `kernel32.dll`).

---

## Usage

```powershell
.\tracker.exe start       # start tracking (Ctrl+C to stop)
.\tracker.exe report      # today's totals, per project and per app
.\tracker.exe projects    # list known projects
.\tracker.exe reset       # clear today's data

# Manually register a project with alias keywords
.\tracker.exe project add smart-locker "Smart Locker" IMBox

# Remove
.\tracker.exe project rm old-project
```

### Live output

```
[tracker] started — Ctrl+C to stop
[14:02:08] Coding        first_app
[14:17:32] Browsing      go.dev
[14:23:11] Coding        smart-locker
[14:46:45] (idle)
[14:52:04] Coding        first_app
[15:10:19] Communication WhatsApp
```

### Report output

```
Today — 2026-12-19

Projects (across all apps):
  first_app                              2h 51m
  smart-locker                           1h 42m
  tracker                                  38m

By app category:
  Coding  (3h 24m)
    first_app                                 2h 11m
    smart-locker                              1h 05m
  AI  (1h 10m)
    Claude                                    1h 10m
  Browsing  (41m)
    github.com                                  23m
    pkg.go.dev                                  18m
```

---

## How it works

```mermaid
flowchart LR
    A[GetForegroundWindow] --> B[GetWindowTextW]
    A --> C[QueryFullProcessImageName]
    B --> D[Parse title per app]
    C --> D
    D --> E{Known app?}
    E -- VS Code / editor --> F[Extract project from title]
    E -- Browser / chat --> G[Extract page/chat title]
    E -- Unknown --> H[Fallback: process name]
    F --> I[Learn as project]
    I --> J[Match against known projects]
    G --> J
    H --> J
    J --> K[(Daily JSON)]
    L[GetLastInputInfo] --> M{Idle > 2min?}
    M -- yes --> N[Pause tracking]
    M -- no --> A
```

Every 5 seconds the tracker:

1. Queries the Windows API for the foreground window's **title** and **process name**.
2. Runs per-app parsers (VS Code / JetBrains editors / Chrome / Firefox / Claude / Discord / …) to extract a meaningful **subject** from the window title.
3. Editor subjects (folder names like `first_app`) are auto-added to a **project registry**.
4. For every other window, the title is substring-matched against the registry to attribute time to a project.
5. If the user has been idle more than 2 minutes, nothing is counted.

---

## Data location

- Daily totals: `%APPDATA%\tracker\YYYY-MM-DD.json`
- Project registry: `%APPDATA%\tracker\projects.json`

Delete either file at any time — safe.

---

## Tech

- Go 1.21+
- `golang.org/x/sys/windows` (user32 / kernel32 wrappers)
- Pure Go, `CGO_ENABLED=0`, produces a single static binary

---

## License

MIT
