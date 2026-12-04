package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"
)

// ---- projects ---------------------------------------------------------------

// AddProject registers a project; a path already registered is ErrExists.
func (s *Store) AddProject(p *Project) error {
	if p.AddedAt.IsZero() {
		p.AddedAt = now()
	}
	var n int64
	if err := s.db.Model(&Project{}).Where("path = ?", p.Path).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("project %s: %w", p.Path, ErrExists)
	}
	return s.db.Create(p).Error
}

// Projects lists every project, by name.
func (s *Store) Projects() ([]Project, error) {
	var out []Project
	err := s.db.Order("name COLLATE NOCASE, id").Find(&out).Error
	return out, err
}

// Project returns one project.
func (s *Store) Project(id int64) (*Project, error) {
	var p Project
	err := s.db.First(&p, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFound("project", id)
	}
	return &p, err
}

// ProjectByPath returns the project registered at path.
func (s *Store) ProjectByPath(path string) (*Project, error) {
	var p Project
	err := s.db.Where("path = ?", path).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFound("project", path)
	}
	return &p, err
}

// CacheProject stores the name and prefix read from the project's file.
func (s *Store) CacheProject(id int64, name, prefix string) error {
	return s.db.Model(&Project{}).Where("id = ?", id).Updates(map[string]any{"name": name, "prefix": prefix}).Error
}

// SetWatch switches a project's Watch.
func (s *Store) SetWatch(id int64, on bool) (*Project, error) {
	res := s.db.Model(&Project{}).Where("id = ?", id).Update("watch", on)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, notFound("project", id)
	}
	return s.Project(id)
}

// RemoveProject deletes a project with its runs, results and screenshots
// (the PNG files too).
func (s *Store) RemoveProject(id int64) error {
	var paths []string
	err := s.db.Raw(`SELECT sh.path FROM shots sh JOIN results r ON r.id = sh.result_id JOIN runs ru ON ru.id = r.run_id
		WHERE ru.project_id = ?`, id).Scan(&paths).Error
	if err != nil {
		return err
	}
	var runIDs []int64
	if err := s.db.Raw(`SELECT id FROM runs WHERE project_id = ?`, id).Scan(&runIDs).Error; err != nil {
		return err
	}
	res := s.db.Delete(&Project{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return notFound("project", id)
	}
	for _, p := range paths {
		os.Remove(filepath.Join(s.dir, filepath.FromSlash(p)))
	}
	for _, r := range runIDs {
		os.Remove(s.LogPath(r))
	}
	return nil
}

// ---- runs -------------------------------------------------------------------

// CreateRun inserts a run.
func (s *Store) CreateRun(r *Run) error {
	if r.StartedAt.IsZero() {
		r.StartedAt = now()
	}
	return s.db.Create(r).Error
}

// SaveRun writes every field of a run.
func (s *Store) SaveRun(r *Run) error { return s.db.Save(r).Error }

// Run returns one run.
func (s *Store) Run(id int64) (*Run, error) {
	var r Run
	err := s.db.First(&r, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFound("run", id)
	}
	return &r, err
}

// Runs lists a project's runs newest first: of one kind ("" for both), at
// most limit, older than beforeID when it is set.
func (s *Store) Runs(projectID int64, kind string, limit int, beforeID int64) ([]Run, error) {
	q := s.db.Where("project_id = ?", projectID)
	if kind != "" {
		q = q.Where("kind = ?", kind)
	}
	if beforeID > 0 {
		q = q.Where("id < ?", beforeID)
	}
	if limit <= 0 {
		limit = 50
	}
	var out []Run
	err := q.Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// OpenSession returns the project's open manual session, or nil.
func (s *Store) OpenSession(projectID int64) (*Run, error) {
	var r Run
	err := s.db.Where("project_id = ? AND kind = ? AND state = ?", projectID, KindManual, StateRunning).Order("id DESC").First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &r, err
}

// AbandonRunning ends the automated runs a previous server left running
// (it stopped or crashed meanwhile), as error runs with message. Manual
// sessions stay open. It returns how many it ended.
func (s *Store) AbandonRunning(message string) (int64, error) {
	res := s.db.Model(&Run{}).Where("kind = ? AND state = ?", KindAutomated, StateRunning).
		Updates(map[string]any{"state": StateError, "message": message, "finished_at": now(), "running": 0, "pending": 0})
	return res.RowsAffected, res.Error
}

// LastRunWithType returns the project's newest automated run that held
// this type and is finished; with complete, only one that ran to its end
// (passed or failed). nil when there is none.
func (s *Store) LastRunWithType(projectID int64, typ string, complete bool) (*Run, error) {
	states := []string{StatePassed, StateFailed, StateStopped, StateError}
	if complete {
		states = []string{StatePassed, StateFailed}
	}
	var runs []Run
	err := s.db.Where("project_id = ? AND kind = ? AND state IN ? AND (',' || types || ',') LIKE ?",
		projectID, KindAutomated, states, "%,"+typ+",%").Order("id DESC").Limit(1).Find(&runs).Error
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// LastFullRun returns the project's newest automated run that held this
// type, ran to its end (passed or failed) and was not narrowed to some
// scenarios: the run whose tests a new run expects. nil when there is none.
func (s *Store) LastFullRun(projectID int64, typ string) (*Run, error) {
	var runs []Run
	err := s.db.Where("project_id = ? AND kind = ? AND state IN ? AND selection = '' AND (',' || types || ',') LIKE ?",
		projectID, KindAutomated, []string{StatePassed, StateFailed}, "%,"+typ+",%").Order("id DESC").Limit(1).Find(&runs).Error
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// LastSession returns the project's newest manual session, or nil.
func (s *Store) LastSession(projectID int64) (*Run, error) {
	var runs []Run
	err := s.db.Where("project_id = ? AND kind = ?", projectID, KindManual).Order("id DESC").Limit(1).Find(&runs).Error
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// ---- results ----------------------------------------------------------------

// AddResult inserts a result.
func (s *Store) AddResult(r *Result) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now()
	}
	return s.db.Create(r).Error
}

// SaveResult writes every field of a result.
func (s *Store) SaveResult(r *Result) error { return s.db.Save(r).Error }

// Result returns one result.
func (s *Store) Result(id int64) (*Result, error) {
	var r Result
	err := s.db.First(&r, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, notFound("result", id)
	}
	return &r, err
}

// Results returns a run's results in the order they came.
func (s *Store) Results(runID int64) ([]Result, error) {
	var out []Result
	err := s.db.Where("run_id = ?", runID).Order("id").Find(&out).Error
	return out, err
}

// ResultIn returns the result for a test name of a type in a run, or nil.
func (s *Store) ResultIn(runID int64, typ, testName string) (*Result, error) {
	var out []Result
	err := s.db.Where("run_id = ? AND type = ? AND test_name = ?", runID, typ, testName).Order("id DESC").Limit(1).Find(&out).Error
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// ResultRow is a result with its run's facts.
type ResultRow struct {
	Result
	RunKind     string
	RunCommit   string
	RunDirty    bool
	RunState    string
	RunStarted  time.Time
	RunFinished *time.Time
}

const rowColumns = `r.*, ru.kind AS run_kind, ru.git_commit AS run_commit, ru.dirty AS run_dirty, ru.state AS run_state,
	ru.started_at AS run_started, ru.finished_at AS run_finished`

// LatestScenarioResults returns, for each type and scenario ID of the
// project, the results of the newest run that held a test of that type for
// that scenario.
func (s *Store) LatestScenarioResults(projectID int64) ([]ResultRow, error) {
	var out []ResultRow
	err := s.db.Raw(`SELECT `+rowColumns+` FROM results r
		JOIN runs ru ON ru.id = r.run_id
		JOIN (SELECT r2.type AS type, r2.scenario_id AS scenario_id, MAX(r2.run_id) AS run_id
		      FROM results r2 JOIN runs ru2 ON ru2.id = r2.run_id
		      WHERE ru2.project_id = ? AND r2.scenario_id IS NOT NULL
		      GROUP BY r2.type, r2.scenario_id) m
		  ON m.type = r.type AND m.scenario_id = r.scenario_id AND m.run_id = r.run_id
		WHERE ru.project_id = ?
		ORDER BY r.id`, projectID, projectID).Scan(&out).Error
	return out, err
}

// ScenarioResults returns a scenario's results newest first, at most limit.
func (s *Store) ScenarioResults(projectID int64, scenarioID string, limit int) ([]ResultRow, error) {
	var out []ResultRow
	err := s.db.Raw(`SELECT `+rowColumns+` FROM results r JOIN runs ru ON ru.id = r.run_id
		WHERE ru.project_id = ? AND r.scenario_id = ?
		ORDER BY r.run_id DESC, r.id DESC LIMIT ?`, projectID, scenarioID, limit).Scan(&out).Error
	return out, err
}

// KnownTest is a test name that held a scenario in an earlier run.
type KnownTest struct {
	Package    string
	TestName   string
	ScenarioID string
}

// KnownTests lists the distinct tests of a type that held one of these
// scenarios in the project's earlier runs.
func (s *Store) KnownTests(projectID int64, typ string, ids []string) ([]KnownTest, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var out []KnownTest
	err := s.db.Raw(`SELECT DISTINCT r.package AS package, r.test_name AS test_name, r.scenario_id AS scenario_id
		FROM results r JOIN runs ru ON ru.id = r.run_id
		WHERE ru.project_id = ? AND ru.kind = ? AND r.type = ? AND r.scenario_id IN ?`,
		projectID, KindAutomated, typ, ids).Scan(&out).Error
	return out, err
}

// TypeCounts counts a run's results of one type by outcome.
func (s *Store) TypeCounts(runID int64, typ string) (map[string]int, error) {
	var rows []struct {
		Outcome string
		N       int
	}
	err := s.db.Raw(`SELECT outcome, COUNT(*) AS n FROM results WHERE run_id = ? AND type = ? GROUP BY outcome`, runID, typ).Scan(&rows).Error
	out := map[string]int{}
	for _, r := range rows {
		out[r.Outcome] = r.N
	}
	return out, err
}

// ---- screenshots ------------------------------------------------------------

// AddShot stores a PNG for a result: the file in <data>/shots, then its
// record.
func (s *Store) AddShot(resultID int64, png []byte) (*Shot, error) {
	if _, err := s.Result(resultID); err != nil {
		return nil, err
	}
	sh := &Shot{ResultID: resultID, CreatedAt: now()}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		sh.Path = "pending"
		if err := tx.Create(sh).Error; err != nil {
			return err
		}
		sh.Path = fmt.Sprintf("%s/%d.png", ShotsDir, sh.ID)
		if err := os.WriteFile(filepath.Join(s.dir, filepath.FromSlash(sh.Path)), png, 0o644); err != nil {
			return err
		}
		return tx.Model(sh).Update("path", sh.Path).Error
	})
	if err != nil {
		return nil, err
	}
	return sh, nil
}

// Shot returns a screenshot's record and its file's absolute path.
func (s *Store) Shot(id int64) (*Shot, string, error) {
	var sh Shot
	err := s.db.First(&sh, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", notFound("screenshot", id)
	}
	if err != nil {
		return nil, "", err
	}
	return &sh, filepath.Join(s.dir, filepath.FromSlash(sh.Path)), nil
}

// ShotsOf returns the screenshots of these results, by result.
func (s *Store) ShotsOf(resultIDs []int64) (map[int64][]Shot, error) {
	out := map[int64][]Shot{}
	if len(resultIDs) == 0 {
		return out, nil
	}
	var shots []Shot
	if err := s.db.Where("result_id IN ?", resultIDs).Order("id").Find(&shots).Error; err != nil {
		return nil, err
	}
	for _, sh := range shots {
		out[sh.ResultID] = append(out[sh.ResultID], sh)
	}
	return out, nil
}

// ScenarioShots returns the screenshots of a scenario's results, newest
// first.
func (s *Store) ScenarioShots(projectID int64, scenarioID string) ([]Shot, error) {
	var out []Shot
	err := s.db.Raw(`SELECT sh.* FROM shots sh JOIN results r ON r.id = sh.result_id JOIN runs ru ON ru.id = r.run_id
		WHERE ru.project_id = ? AND r.scenario_id = ? ORDER BY sh.id DESC`, projectID, scenarioID).Scan(&out).Error
	return out, err
}
