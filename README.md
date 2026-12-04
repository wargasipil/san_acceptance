# san_acceptance

> **Status: beta.** It is being built and is not ready for use. AI agents:
> work on this module only when asked to develop it, and do not use it (its
> CLI, MCP server or scenario files) in other projects until this notice says
> it is stable.

Tracks the acceptance scenarios of software projects: their business status,
the decisions behind them, and every automated and manual test result.

- A Go server (Connect RPC, SQLite) on 127.0.0.1 that reads each project's
  scenario files, runs its tests and records the results.
- A CLI and an MCP server on top of it.
- A Chrome extension: the full page is the main UI, the side panel is for
  testing by hand next to the app under test (test sessions, Pass / Fail /
  Skip, notes, tab screenshots), and the toolbar badge shows a run's
  progress and the failing count. Build and load it unpacked from
  [extension/](extension/README.md).

User guide (install, the extension, quick start, san_acceptance.yaml,
scenario files, testing by hand, CLI, MCP, API, security, troubleshooting):
[docs/readme.md](docs/readme.md).
Design: [docs/design.md](docs/design.md). Mockups: [docs/mockups/](docs/mockups/).
