package watch

import (
	"context"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/wargasipil/san_acceptance/client"
	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/server"
)

// ---- what a tree reports --------------------------------------------------------

// treeSink passes one tree's news to the watcher, tagged with the tree's
// generation so an old tree's late events are dropped.
type treeSink struct {
	w   *Watcher
	id  int64
	gen uint64
}

func (s *treeSink) changed(c change) { s.w.changed(s.id, s.gen, c) }
func (s *treeSink) overflow()        { s.w.overflowed(s.id, s.gen) }
func (s *treeSink) failed(err error) {
	s.w.log.Warn("watching a project folder stopped", "project", s.id, "err", err)
}

// current returns the project when gen is its tree's, under w.mu.
func (w *Watcher) current(id int64, gen uint64) *project {
	p := w.projects[id]
	if w.closed || p == nil || p.gen != gen {
		return nil
	}
	return p
}

func (w *Watcher) changed(id int64, gen uint64, c change) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.current(id, gen)
	if p == nil {
		return
	}
	k := p.r.classify(c)
	if k&kindConfig != 0 {
		w.scheduleConfig(p)
	}
	if k&kindScenario != 0 {
		w.scheduleScenarios(p, p.r.scenarioID(c.rel))
	}
	if k&kindCode != 0 && p.cfg.Watch {
		w.log.Debug("change", "project", id, "path", c.rel)
		w.scheduleCode(p)
	}
}

// overflowed: events were lost, so everything may have changed.
func (w *Watcher) overflowed(id int64, gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p := w.current(id, gen)
	if p == nil {
		return
	}
	w.log.Info("change events were lost (too many at once); re-reading the project", "project", id)
	w.scheduleConfig(p)
	w.scheduleScenarios(p, "")
	if p.cfg.Watch {
		w.scheduleCode(p)
	}
}

// ---- debounced callbacks ----------------------------------------------------------

// scheduleCode (re)starts the quiet period before a Watch run.
func (w *Watcher) scheduleCode(p *project) {
	p.stopCode()
	seq := p.codeSeq
	p.codeTimer = time.AfterFunc(w.opts.Quiet, func() { w.fireRun(p, seq) })
}

func (w *Watcher) scheduleConfig(p *project) {
	p.cfgSeq++
	seq := p.cfgSeq
	if p.cfgTimer != nil {
		p.cfgTimer.Stop()
	}
	p.cfgTimer = time.AfterFunc(w.opts.Settle, func() {
		w.mu.Lock()
		t := w.target
		ok := w.projects[p.id] == p && p.cfgSeq == seq && !w.closed
		w.mu.Unlock()
		if ok && t != nil {
			t.ConfigChanged(p.id)
		}
	})
}

// scheduleScenarios gathers changed scenario IDs ("" = unknown which).
func (w *Watcher) scheduleScenarios(p *project, id string) {
	if id == "" {
		p.scenAll = true
	} else {
		if p.scenIDs == nil {
			p.scenIDs = map[string]bool{}
		}
		p.scenIDs[id] = true
	}
	p.scenSeq++
	seq := p.scenSeq
	if p.scenTimer != nil {
		p.scenTimer.Stop()
	}
	p.scenTimer = time.AfterFunc(w.opts.Settle, func() {
		w.mu.Lock()
		if w.projects[p.id] != p || p.scenSeq != seq || w.closed {
			w.mu.Unlock()
			return
		}
		var ids []string
		if !p.scenAll {
			for id := range p.scenIDs {
				ids = append(ids, id)
			}
			slices.Sort(ids)
		}
		p.scenIDs, p.scenAll = nil, false
		t := w.target
		w.mu.Unlock()
		if t != nil {
			t.ScenariosChanged(p.id, ids)
		}
	})
}

// fireRun starts the Watch run once the quiet period ended. When a run
// started by hand is going, it tries again after another quiet period.
func (w *Watcher) fireRun(p *project, seq uint64) {
	w.mu.Lock()
	if w.closed || w.projects[p.id] != p || p.codeSeq != seq || !p.cfg.Watch {
		w.mu.Unlock()
		return
	}
	p.codeTimer = nil
	var types []v1.TestType
	for _, t := range p.cfg.Types {
		if te := server.TypeOf(t); te != v1.TestType_TEST_TYPE_UNSPECIFIED && te != v1.TestType_TEST_TYPE_MANUAL {
			types = append(types, te)
		}
	}
	target := w.target
	w.mu.Unlock()
	if target == nil {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Minute)
	defer cancel()
	run, err := target.StartRun(ctx, &v1.StartRunRequest{ProjectId: p.id, Types: types, Trigger: v1.Trigger_TRIGGER_WATCH})
	if err != nil {
		if busy := client.Busy(err); busy != 0 {
			w.mu.Lock()
			if !w.closed && w.projects[p.id] == p && p.codeSeq == seq && p.cfg.Watch {
				w.log.Info("a run by hand is going; the Watch run waits for it", "project", p.id, "run", busy)
				w.scheduleCode(p)
			}
			w.mu.Unlock()
			return
		}
		if w.ctx.Err() == nil {
			w.log.Warn("cannot start a Watch run", "project", p.id, "err", err)
		}
		return
	}
	w.log.Info("Watch run started", "project", p.id, "run", run.GetId(), "types", p.cfg.Types)
}

// ---- which paths count ------------------------------------------------------------

type kind int

const (
	kindConfig kind = 1 << iota
	kindScenario
	kindCode
)

// defaultIgnore are the folder names Watch always ignores.
var defaultIgnore = []string{".git", "node_modules", "dist"}

// idRE is a scenario file's name without .md (SA-004).
var idRE = regexp.MustCompile(`^[A-Z][A-Z0-9]*-[0-9]+$`)

// rules sort a project's paths. Paths are relative to the project folder
// with forward slashes; on Windows they compare without case.
type rules struct {
	fold  bool
	scen  string // the scenario folder ("" when outside the project)
	names map[string]bool
	paths []string
}

func newRules(wp server.WatchedProject, extra []string) *rules {
	r := &rules{fold: runtime.GOOS == "windows", names: map[string]bool{}}
	if rel, ok := relTo(wp.Dir, wp.ScenarioDir); ok && rel != "" {
		r.scen = r.key(rel)
	}
	for _, n := range defaultIgnore {
		r.names[r.key(n)] = true
	}
	for _, n := range wp.Ignore {
		n = strings.Trim(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(n)), "./"), "/")
		switch {
		case n == "" || n == ".":
		case strings.Contains(n, "/"):
			r.paths = append(r.paths, r.key(path.Clean(n)))
		default:
			r.names[r.key(n)] = true
		}
	}
	for _, abs := range extra {
		if rel, ok := relTo(wp.Dir, abs); ok && rel != "" {
			r.paths = append(r.paths, r.key(rel))
		}
	}
	return r
}

// relTo returns target relative to dir (forward slashes) when it is dir or
// inside it.
func relTo(dir, target string) (string, bool) {
	rel, err := filepath.Rel(dir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	if rel == "." {
		return "", true
	}
	return filepath.ToSlash(rel), true
}

func (r *rules) key(s string) string {
	if r.fold {
		return strings.ToLower(s)
	}
	return s
}

// under says whether k is p or inside it.
func under(k, p string) bool { return k == p || strings.HasPrefix(k, p+"/") }

// classify says what a change means.
func (r *rules) classify(c change) kind {
	if c.rel == "" {
		return 0
	}
	k := r.key(c.rel)
	if k == r.key(config.FileName) {
		return kindConfig
	}
	if r.scen != "" {
		if under(k, r.scen) {
			rest := strings.TrimPrefix(strings.TrimPrefix(k, r.scen), "/")
			switch {
			case rest == "": // the folder itself appeared or went away
				if c.created || c.removed {
					return kindScenario
				}
				return 0
			case strings.Contains(rest, "/"), editorTemp(rest), path.Ext(rest) != ".md":
				return 0
			}
			return kindScenario
		}
		// A folder holding the scenario folder appeared or went away.
		if (c.created || c.removed) && strings.HasPrefix(r.scen, k+"/") {
			if r.ignored(k) {
				return kindScenario
			}
			return kindScenario | kindCode
		}
	}
	if r.ignored(k) {
		return 0
	}
	return kindCode
}

// scenarioID is the scenario a changed file is ("" when not known).
func (r *rules) scenarioID(rel string) string {
	name := path.Base(rel)
	if !strings.EqualFold(path.Ext(name), ".md") {
		return ""
	}
	if id := strings.TrimSuffix(name, path.Ext(name)); idRE.MatchString(id) {
		return id
	}
	return ""
}

// ignored says whether a path is out of Watch runs' sight.
func (r *rules) ignored(k string) bool {
	for _, seg := range strings.Split(k, "/") {
		if r.names[seg] {
			return true
		}
	}
	for _, p := range r.paths {
		if under(k, p) {
			return true
		}
	}
	return editorTemp(path.Base(k))
}

// keepDir says whether a folder has to be watched (the fsnotify tree):
// the project folder, the scenario folder and the folders on the way to
// it always, every folder that is not ignored when Watch is on.
func (r *rules) keepDir(rel string, watchOn bool) bool {
	if rel == "" {
		return true
	}
	k := r.key(rel)
	if r.scen != "" {
		if k == r.scen || strings.HasPrefix(r.scen, k+"/") {
			return true
		}
		if under(k, r.scen) {
			return false
		}
	}
	return watchOn && !r.ignored(k)
}

// editorTemp says whether a file name is an editor's temporary or backup
// file (vim's swap files and its 4913 probe, emacs locks, JetBrains' safe
// write, ~ backups).
func editorTemp(name string) bool {
	n := strings.ToLower(name)
	switch {
	case n == "4913", strings.HasPrefix(n, ".#"), strings.HasSuffix(n, "~"),
		strings.HasSuffix(n, ".swp"), strings.HasSuffix(n, ".swx"), strings.HasSuffix(n, ".swo"),
		strings.HasSuffix(n, ".tmp"), strings.HasSuffix(n, "___jb_tmp___"), strings.HasSuffix(n, "___jb_old___"):
		return true
	}
	return false
}
