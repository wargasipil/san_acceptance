// Package store keeps san_acceptance's per-PC data in SQLite
// (<data>/san_acceptance.db) through GORM, with the pure-Go glebarez/sqlite
// driver, so the server builds without cgo: the registered projects, runs,
// results and screenshot records. Screenshots themselves are PNG files in
// <data>/shots. Scenarios are not here: they are files in each project.
//
// The schema is created and changed by goose migrations embedded from
// migrations/; one applied is never edited, a change is a new file.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

//go:embed migrations/*.sql
var migrations embed.FS

// File is the database's name in the data folder.
const File = "san_acceptance.db"

// ShotsDir is the screenshot folder's name in the data folder.
const ShotsDir = "shots"

// LogsDir is the folder in the data folder holding each automated run's
// output, <run id>.log.
const LogsDir = "logs"

// The store's errors wrap one of these.
var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
)

// Run kinds.
const (
	KindAutomated = "automated"
	KindManual    = "manual"
)

// Run states.
const (
	StateRunning = "running"
	StatePassed  = "passed"
	StateFailed  = "failed"
	StateStopped = "stopped"
	StateError   = "error"
)

// Result outcomes.
const (
	Pass  = "pass"
	Fail  = "fail"
	Skip  = "skip"
	Error = "error"
)

// Project is a registered project folder.
type Project struct {
	ID int64 `gorm:"primaryKey"`
	// Path is absolute, with forward slashes.
	Path    string
	Name    string
	Prefix  string
	Watch   bool
	AddedAt time.Time
}

// Run is an automated run or a manual session.
type Run struct {
	ID        int64 `gorm:"primaryKey"`
	ProjectID int64
	Kind      string
	// Types are comma-separated (unit,integration).
	Types string
	// Selection is JSON (empty: everything).
	Selection  string
	Trigger    string
	Commit     string `gorm:"column:git_commit"`
	Dirty      bool
	StartedAt  time.Time
	FinishedAt *time.Time
	State      string
	Message    string
	Running    int
	Passed     int
	Failed     int
	Skipped    int
	Pending    int
	Done       int
}

// TypeList splits Types.
func (r *Run) TypeList() []string {
	if r.Types == "" {
		return nil
	}
	return strings.Split(r.Types, ",")
}

// HasType says whether the run held this type.
func (r *Run) HasType(t string) bool {
	for _, x := range r.TypeList() {
		if x == t {
			return true
		}
	}
	return false
}

// Result is one test's result, or one manual mark.
type Result struct {
	ID         int64 `gorm:"primaryKey"`
	RunID      int64
	Type       string
	Package    string `gorm:"column:package"`
	TestName   string
	ScenarioID *string
	Outcome    string
	DurationMS int64 `gorm:"column:duration_ms"`
	Output     string
	Note       string
	CreatedAt  time.Time
}

// Scenario returns the scenario ID or "".
func (r *Result) Scenario() string {
	if r.ScenarioID == nil {
		return ""
	}
	return *r.ScenarioID
}

// Shot is a screenshot attached to a result. Path is relative to the data
// folder.
type Shot struct {
	ID        int64 `gorm:"primaryKey"`
	ResultID  int64
	Path      string
	CreatedAt time.Time
}

// Store is the database.
type Store struct {
	db  *gorm.DB
	dir string
}

// Open opens (creating) the database in dir and applies the migrations not
// applied yet.
func Open(dir string, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{ShotsDir, LogsDir} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, File)
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"), &gorm.Config{
		Logger: logger.NewSlogLogger(log, logger.Config{
			SlowThreshold:             time.Second,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
		}),
		NowFunc: func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	// One connection: SQLite writes one at a time anyway, and this way the
	// server never meets "database is locked" from itself.
	sqlDB.SetMaxOpenConns(1)
	fsys, err := fs.Sub(migrations, "migrations")
	if err != nil {
		sqlDB.Close()
		return nil, err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, sqlDB, fsys)
	if err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("%s: migrations: %w", path, err)
	}
	if _, err := p.Up(context.Background()); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("%s: migrate: %w", path, err)
	}
	return &Store{db: db, dir: dir}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// Dir is the data folder.
func (s *Store) Dir() string { return s.dir }

// LogPath is where an automated run's output is kept:
// <data>/logs/<run id>.log.
func (s *Store) LogPath(runID int64) string {
	return filepath.Join(s.dir, LogsDir, fmt.Sprintf("%d.log", runID))
}

func notFound(what string, id any) error { return fmt.Errorf("%s %v: %w", what, id, ErrNotFound) }

func now() time.Time { return time.Now().UTC() }
