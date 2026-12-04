-- +goose Up
CREATE TABLE projects (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    path TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL DEFAULT '',
    prefix TEXT NOT NULL DEFAULT '',
    watch INTEGER NOT NULL DEFAULT 0,
    added_at DATETIME NOT NULL
);

CREATE TABLE runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    types TEXT NOT NULL DEFAULT '',
    selection TEXT NOT NULL DEFAULT '',
    trigger TEXT NOT NULL DEFAULT '',
    git_commit TEXT NOT NULL DEFAULT '',
    dirty INTEGER NOT NULL DEFAULT 0,
    started_at DATETIME NOT NULL,
    finished_at DATETIME,
    state TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT '',
    running INTEGER NOT NULL DEFAULT 0,
    passed INTEGER NOT NULL DEFAULT 0,
    failed INTEGER NOT NULL DEFAULT 0,
    skipped INTEGER NOT NULL DEFAULT 0,
    pending INTEGER NOT NULL DEFAULT 0,
    done INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX runs_project ON runs(project_id, id);

CREATE TABLE results (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    type TEXT NOT NULL,
    package TEXT NOT NULL DEFAULT '',
    test_name TEXT NOT NULL,
    scenario_id TEXT,
    outcome TEXT NOT NULL,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    output TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);
CREATE INDEX results_run ON results(run_id);
CREATE INDEX results_scenario ON results(scenario_id, type, run_id);

CREATE TABLE shots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    result_id INTEGER NOT NULL REFERENCES results(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    created_at DATETIME NOT NULL
);
CREATE INDEX shots_result ON shots(result_id);

-- +goose Down
DROP TABLE shots;
DROP TABLE results;
DROP TABLE runs;
DROP TABLE projects;
