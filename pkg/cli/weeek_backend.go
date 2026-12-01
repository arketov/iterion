package cli

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/weeek/api"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/ops"
)

// ---------------------------------------------------------------------------
// The remote branch: the routes R1…R10 of a server
// ---------------------------------------------------------------------------

// remoteWeeek is the branch of `iterion remote weeek`. The team comes by the
// rule of every team command: --team, the environment, the team of the
// account.
type remoteWeeek struct {
	c    *RemoteClient
	flag string
	team string
}

// NewRemoteWeeek returns the remote branch over a client. teamFlag is --team.
func NewRemoteWeeek(c *RemoteClient, teamFlag string) WeeekBackend {
	return &remoteWeeek{c: c, flag: teamFlag}
}

func (r *remoteWeeek) Team(ctx context.Context) (string, error) {
	if r.team != "" {
		return r.team, nil
	}
	team, err := r.c.ResolveTeam(ctx, r.flag)
	if err != nil {
		return "", err
	}
	r.team = team
	return team, nil
}

// call sends a request to a route of the family. The path is spelled whole,
// with {id} where the team stands, as the route is registered: the gate that
// holds the paths of the CLI against the routes of the server reads it so, and
// a route renamed on one side only is found.
func (r *remoteWeeek) call(ctx context.Context, method, path string, in any) ([]byte, error) {
	team, err := r.Team(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := r.c.Call(ctx, method, strings.ReplaceAll(path, "{id}", url.PathEscape(team)), in, nil)
	if err != nil {
		return nil, weeekRemoteError(err)
	}
	return raw, nil
}

func (r *remoteWeeek) State(ctx context.Context) ([]byte, error) {
	return r.call(ctx, "GET", "/api/teams/{id}/weeek-binding", nil)
}

func (r *remoteWeeek) SetToken(ctx context.Context, value string) ([]byte, error) {
	return r.call(ctx, "PUT", "/api/teams/{id}/weeek-binding/token", api.WeeekTokenRequest{Token: value})
}

func (r *remoteWeeek) Projects(ctx context.Context) ([]byte, error) {
	return r.call(ctx, "GET", "/api/teams/{id}/weeek-binding/projects", nil)
}

func (r *remoteWeeek) Boards(ctx context.Context, projectID int64) ([]byte, error) {
	return r.call(ctx, "GET", "/api/teams/{id}/weeek-binding/boards?project_id="+strconv.FormatInt(projectID, 10), nil)
}

func (r *remoteWeeek) Columns(ctx context.Context, boardID int64) ([]byte, error) {
	return r.call(ctx, "GET", "/api/teams/{id}/weeek-binding/columns?board_id="+strconv.FormatInt(boardID, 10), nil)
}

func (r *remoteWeeek) Create(ctx context.Context, s api.WeeekSettings) ([]byte, error) {
	return r.call(ctx, "POST", "/api/teams/{id}/weeek-binding", s)
}

func (r *remoteWeeek) Update(ctx context.Context, s api.WeeekSettings) ([]byte, error) {
	return r.call(ctx, "PUT", "/api/teams/{id}/weeek-binding", s)
}

func (r *remoteWeeek) Enable(ctx context.Context) ([]byte, error) {
	return r.call(ctx, "POST", "/api/teams/{id}/weeek-binding/enable", nil)
}

func (r *remoteWeeek) Disable(ctx context.Context) ([]byte, error) {
	return r.call(ctx, "POST", "/api/teams/{id}/weeek-binding/disable", nil)
}

func (r *remoteWeeek) Delete(ctx context.Context) error {
	_, err := r.call(ctx, "DELETE", "/api/teams/{id}/weeek-binding", nil)
	return err
}

// ---------------------------------------------------------------------------
// The local branch: the stores of the project, no server
// ---------------------------------------------------------------------------

// localWeeek is the branch of `iterion weeek`: the same operations the REST
// handlers call, over the binding file, the sealed secrets of the project and
// the native board of the store directory. The key of the binding is `local`.
type localWeeek struct {
	ops *ops.Ops
}

// OpenLocalWeeek opens the local branch over a store directory (empty: the
// managed store of the working directory, as `iterion secret` and `iterion
// issue` resolve it). The returned function closes what was opened. It does no
// pass: the passes are the worker of a running studio.
//
// The stores are the ones the studio reads (pkg/server weeekSeams): the file of
// the bindings next to the native board, the secrets file of the project
// directory (never the machine-wide layer unless it is the same directory) and
// the sealing key of the machine, taken only when a token is sealed or opened.
// A store that cannot be opened is a missing seam, not a failed start: the
// operations that need it answer with the error of the catalog.
func OpenLocalWeeek(storeDir string) (WeeekBackend, func(), error) {
	resolved := store.ResolveStoreDir(cwd(), storeDir)
	deps := ops.Deps{Bindings: binding.NewFileStore(binding.FilePath(resolved))}
	var closers []func()
	closeAll := func() {
		for _, c := range closers {
			c()
		}
	}

	if ns, err := native.NewStore(filepath.Join(resolved, "dispatcher")); err == nil {
		closers = append(closers, func() { _ = ns.Close() })
		deps.Boards = func(string) native.BoardStore { return ns }
	}
	if layered, err := LocalSecretStores(resolved); err == nil {
		if proj, ok := layered.Project(); ok {
			deps.Secrets = proj
		} else {
			deps.Secrets = layered.Global()
		}
		deps.Sealer = secrets.NewLazyLocalSealer(store.GlobalIterionDataDir(), iterlog.New(iterlog.LevelWarn, os.Stderr).Warn)
	}
	o, err := ops.New(deps)
	if err != nil {
		closeAll()
		return nil, nil, err
	}
	return &localWeeek{ops: o}, closeAll, nil
}

func (l *localWeeek) fail(err error, tokenRoute bool) error {
	return &WeeekLocalError{Failure: api.Describe(err, tokenRoute), cause: err}
}

func (l *localWeeek) Team(context.Context) (string, error) { return api.LocalKey, nil }

// answer is the body of an answer: the document a server writes for the same
// operation.
func answer(v any) ([]byte, error) { return json.Marshal(v) }

func (l *localWeeek) State(ctx context.Context) ([]byte, error) {
	doc, err := l.ops.State(ctx, api.LocalKey)
	if err != nil {
		return nil, l.fail(err, false)
	}
	return answer(doc)
}

func (l *localWeeek) SetToken(ctx context.Context, value string) ([]byte, error) {
	// Locally there is no operator to name as the creator of the token.
	doc, _, err := l.ops.SetToken(ctx, api.LocalKey, value, "")
	if err != nil {
		return nil, l.fail(err, true)
	}
	return answer(doc)
}

func (l *localWeeek) Projects(ctx context.Context) ([]byte, error) {
	list, err := l.ops.Projects(ctx, api.LocalKey)
	if err != nil {
		return nil, l.fail(err, false)
	}
	out := api.WeeekProjects{Projects: make([]api.WeeekProject, 0, len(list))}
	for _, p := range list {
		out.Projects = append(out.Projects, api.WeeekProject{ID: p.ID, Name: p.Name})
	}
	return answer(out)
}

func (l *localWeeek) Boards(ctx context.Context, projectID int64) ([]byte, error) {
	list, err := l.ops.Boards(ctx, api.LocalKey, projectID)
	if err != nil {
		return nil, l.fail(err, false)
	}
	out := api.WeeekBoards{Boards: make([]api.WeeekBoard, 0, len(list))}
	for _, b := range list {
		out.Boards = append(out.Boards, api.WeeekBoard{ID: b.ID, Name: b.Name, ProjectID: b.ProjectID, IsPrivate: b.IsPrivate})
	}
	return answer(out)
}

func (l *localWeeek) Columns(ctx context.Context, boardID int64) ([]byte, error) {
	list, err := l.ops.Columns(ctx, api.LocalKey, boardID)
	if err != nil {
		return nil, l.fail(err, false)
	}
	out := api.WeeekColumns{Columns: make([]api.WeeekColumn, 0, len(list))}
	for _, c := range list {
		out.Columns = append(out.Columns, api.WeeekColumn{ID: c.ID, Name: c.Name, BoardID: c.BoardID})
	}
	return answer(out)
}

// settings reads the request the way the handlers of R6 and R7 do: an absent
// interval is the default, an explicit 0 stays 0 for the first layer to refuse.
func localSettings(s api.WeeekSettings) ops.Settings {
	out := ops.Settings{ProjectID: *s.ProjectID, BoardID: *s.BoardID, EntryState: s.EntryState}
	if s.IntervalSeconds != nil {
		out.IntervalSeconds = *s.IntervalSeconds
	} else {
		out.IntervalSeconds = binding.DefaultIntervalSeconds
	}
	for _, r := range s.Mapping {
		out.Mapping = append(out.Mapping, ops.MapRow{State: r.State, ColumnID: r.ColumnID})
	}
	return out
}

func (l *localWeeek) Create(ctx context.Context, s api.WeeekSettings) ([]byte, error) {
	doc, _, err := l.ops.Create(ctx, api.LocalKey, localSettings(s))
	if err != nil {
		return nil, l.fail(err, false)
	}
	return answer(doc)
}

func (l *localWeeek) Update(ctx context.Context, s api.WeeekSettings) ([]byte, error) {
	doc, _, err := l.ops.Update(ctx, api.LocalKey, localSettings(s))
	if err != nil {
		return nil, l.fail(err, false)
	}
	return answer(doc)
}

func (l *localWeeek) Enable(ctx context.Context) ([]byte, error) {
	doc, _, err := l.ops.Enable(ctx, api.LocalKey)
	if err != nil {
		return nil, l.fail(err, false)
	}
	return answer(doc)
}

func (l *localWeeek) Disable(ctx context.Context) ([]byte, error) {
	doc, _, err := l.ops.Disable(ctx, api.LocalKey)
	if err != nil {
		return nil, l.fail(err, false)
	}
	return answer(doc)
}

func (l *localWeeek) Delete(ctx context.Context) error {
	if _, err := l.ops.Delete(ctx, api.LocalKey); err != nil {
		return l.fail(err, false)
	}
	return nil
}
