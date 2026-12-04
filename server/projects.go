package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"

	v1 "github.com/wargasipil/san_acceptance/gen/san/acceptance/v1"
	"github.com/wargasipil/san_acceptance/internal/config"
	"github.com/wargasipil/san_acceptance/internal/store"
)

type projectService struct{ s *Server }

func (h *projectService) AddProject(ctx context.Context, req *connect.Request[v1.AddProjectRequest]) (*connect.Response[v1.AddProjectResponse], error) {
	s := h.s
	path := strings.TrimSpace(req.Msg.GetPath())
	if path == "" {
		return nil, invalid("the path is empty")
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		return nil, invalid("%s: %v", path, err)
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, invalid("%s is not a folder", slash(dir))
	}
	cfg, err := config.Load(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, precondition("%s has no %s (run san_acceptance init there first)", slash(dir), config.FileName)
		}
		return nil, invalid("%v", err)
	}
	if existing, err := s.findProject(dir, false); err == nil {
		return nil, connect.NewError(connect.CodeAlreadyExists, errorf("%s is already added as %s", slash(dir), existing.Name))
	}
	p := &store.Project{Path: slash(dir), Name: cfg.Name, Prefix: cfg.Prefix}
	if err := s.store.AddProject(p); err != nil {
		return nil, storeErr(err)
	}
	s.log.Info("project added", "id", p.ID, "path", p.Path)
	s.publishProject(p.ID, false)
	s.tellWatcher(p.ID)
	sum, err := s.summary(s.readProject(p))
	if err != nil {
		return nil, storeErr(err)
	}
	return connect.NewResponse(&v1.AddProjectResponse{Project: sum}), nil
}

func (h *projectService) RemoveProject(ctx context.Context, req *connect.Request[v1.RemoveProjectRequest]) (*connect.Response[v1.RemoveProjectResponse], error) {
	s := h.s
	id := req.Msg.GetProjectId()
	if _, err := s.store.Project(id); err != nil {
		return nil, storeErr(err)
	}
	s.runs.stopProject(id, "the project was removed")
	if err := s.store.RemoveProject(id); err != nil {
		return nil, storeErr(err)
	}
	if s.cfg.Watcher != nil {
		s.cfg.Watcher.Unwatch(id)
	}
	s.publishProject(id, true)
	return connect.NewResponse(&v1.RemoveProjectResponse{}), nil
}

func (h *projectService) ListProjects(ctx context.Context, req *connect.Request[v1.ListProjectsRequest]) (*connect.Response[v1.ListProjectsResponse], error) {
	s := h.s
	ps, err := s.store.Projects()
	if err != nil {
		return nil, storeErr(err)
	}
	out := &v1.ListProjectsResponse{}
	for i := range ps {
		sum, err := s.summary(s.readProject(&ps[i]))
		if err != nil {
			return nil, storeErr(err)
		}
		out.Projects = append(out.Projects, sum)
	}
	return connect.NewResponse(out), nil
}

func (h *projectService) GetProject(ctx context.Context, req *connect.Request[v1.GetProjectRequest]) (*connect.Response[v1.GetProjectResponse], error) {
	s := h.s
	var pr *project
	switch {
	case req.Msg.GetProjectId() != 0:
		var err error
		if pr, err = s.loadProject(req.Msg.GetProjectId()); err != nil {
			return nil, err
		}
	case req.Msg.GetPath() != "":
		dir, err := filepath.Abs(req.Msg.GetPath())
		if err != nil {
			return nil, invalid("%v", err)
		}
		p, err := s.findProject(dir, true)
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, errorf("no project is added at %s or a parent folder (san_acceptance add)", slash(dir)))
		}
		pr = s.readProject(p)
	default:
		return nil, invalid("give project_id or path")
	}
	sum, err := s.summary(pr)
	if err != nil {
		return nil, storeErr(err)
	}
	out := &v1.GetProjectResponse{Project: sum}
	if pr.cfg != nil {
		out.Config = configMsg(pr.dir, pr.cfg, pr.text)
	}
	return connect.NewResponse(out), nil
}

// findProject returns the project registered at dir; with inside, also the
// one whose folder holds dir (the deepest).
func (s *Server) findProject(dir string, inside bool) (*store.Project, error) {
	ps, err := s.store.Projects()
	if err != nil {
		return nil, err
	}
	want := pathKey(dir)
	var best *store.Project
	for i := range ps {
		k := pathKey(filepath.FromSlash(ps[i].Path))
		if k == want || inside && strings.HasPrefix(want, k+"/") {
			if best == nil || len(ps[i].Path) > len(best.Path) {
				best = &ps[i]
			}
		}
	}
	if best == nil {
		return nil, store.ErrNotFound
	}
	return best, nil
}

func (h *projectService) SetWatch(ctx context.Context, req *connect.Request[v1.SetWatchRequest]) (*connect.Response[v1.SetWatchResponse], error) {
	s := h.s
	p, err := s.store.SetWatch(req.Msg.GetProjectId(), req.Msg.GetOn())
	if err != nil {
		return nil, storeErr(err)
	}
	s.log.Info("watch switched", "project", p.ID, "on", p.Watch)
	s.publishProject(p.ID, false)
	s.tellWatcher(p.ID)
	return connect.NewResponse(&v1.SetWatchResponse{Project: projectMsg(p, nil)}), nil
}

func (h *projectService) MatchUrl(ctx context.Context, req *connect.Request[v1.MatchUrlRequest]) (*connect.Response[v1.MatchUrlResponse], error) {
	s := h.s
	url := strings.TrimSpace(req.Msg.GetUrl())
	if url == "" {
		return nil, invalid("the url is empty")
	}
	ps, err := s.store.Projects()
	if err != nil {
		return nil, storeErr(err)
	}
	for i := range ps {
		pr := s.readProject(&ps[i])
		if pr.cfg == nil {
			continue
		}
		if pattern, ok := config.MatchURL(pr.cfg.URLs, url); ok {
			sum, err := s.summary(pr)
			if err != nil {
				return nil, storeErr(err)
			}
			return connect.NewResponse(&v1.MatchUrlResponse{Project: sum, Pattern: pattern}), nil
		}
	}
	return connect.NewResponse(&v1.MatchUrlResponse{}), nil
}

func (h *projectService) AddUrl(ctx context.Context, req *connect.Request[v1.AddUrlRequest]) (*connect.Response[v1.AddUrlResponse], error) {
	s := h.s
	pr, err := s.loadProject(req.Msg.GetProjectId())
	if err != nil {
		return nil, err
	}
	if err := pr.needConfig(); err != nil {
		return nil, err
	}
	s.fileMu.Lock()
	cfg, err := config.AddURL(pr.dir, req.Msg.GetPattern())
	s.fileMu.Unlock()
	if err != nil {
		return nil, invalid("%v", err)
	}
	text, _ := os.ReadFile(filepath.Join(pr.dir, config.FileName))
	s.publishProject(pr.p.ID, false)
	return connect.NewResponse(&v1.AddUrlResponse{Config: configMsg(pr.dir, cfg, string(text))}), nil
}
