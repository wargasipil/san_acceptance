# san_acceptance

Tracks the acceptance scenarios of San's projects: their business status,
the decisions behind them, and every automated and manual test result.

- A Go server (Connect RPC, SQLite) on 127.0.0.1 that keeps the scenarios,
  runs the projects' acceptance tests and records the results.
- A Chrome extension: the full page is the main UI, and the side panel is for
  testing by hand next to the app under test.

Status: design.
