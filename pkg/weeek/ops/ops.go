// Package ops is the operations of the WEEEK binding the operator asks for:
// read the state document, enter or replace the token, list the projects, the
// column names of a project, the members and the tags of the workspace, create
// and replace the settings, enable (and resume), disable and delete. The REST
// handlers of pkg/weeek/api and the commands of the CLI call these and nothing
// below them; a pass of the sync (pkg/weeek/reconcile) shares nothing with them
// but the stores and the union of the column names.
//
// Contracts: contracts.md, "Операции и их воплощения", "Документ состояния",
// "Сохранение настроек", "Каталог ошибок". An operation answers a typed error
// (the errors of pkg/weeek/binding, pkg/weeek/token and pkg/weeek/client, the
// two of this package) and the caller maps it to its catalog; none of them
// carries the token.
//
// Off by default (ФТ-1): the package builds a WEEEK client only inside an
// operation that must read WEEEK (the check of a token, a list, the second
// layer of the settings), never at construction.
package ops

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// ErrNativeBoardUnavailable: the states of the native board could not be read
// while the settings were checked (the REST catalog: native_board_unavailable).
// A state that was not verified never enters the map.
var ErrNativeBoardUnavailable = errors.New("the native board cannot be read")

// requestMargin is added to the timeout of one request of the client to get
// the budget of the whole operator request ("Сохранение настроек", п. 7).
const requestMargin = 15 * time.Second

// Deps are the things the point of connection hands over, the same stores the
// worker reads.
type Deps struct {
	// Bindings is the binding store.
	Bindings binding.Store
	// Boards returns the store of the cards of the native board of the team
	// the key names, or nil when there is none. May be nil as a whole: no
	// board resolves, and the checks that need one fail with
	// ErrNativeBoardUnavailable.
	Boards func(key string) native.BoardStore
	// Secrets and Sealer are the sealed secrets of the team. A nil Secrets or
	// Sealer is the state "no secret store": every operation that needs the
	// token fails with token.ErrSecretsUnavailable.
	Secrets token.Store
	Sealer  secrets.Sealer
	// Log is the log of the server.
	Log *log.Logger
	// Now is the clock of the server (time.Now by default).
	Now func() time.Time
	// Client tunes the clients of the operations. Production leaves it zero
	// (the environment of the process); tests point it at the fake server.
	Client client.Options
	// NewClient builds the client of one operation over the opener of the
	// saved token (nil for the check of a candidate). The default is the real
	// client over Client; tests may supply the in-memory twin.
	NewClient func(opener token.Opener) client.ProjectAPI
}

// Ops is the set of operations of one process.
type Ops struct {
	d        Deps
	redactor *token.Redactor
}

// New builds the operations. It builds no client and makes no request.
func New(d Deps) (*Ops, error) {
	if d.Bindings == nil {
		return nil, errors.New("weeek ops: the binding store is required")
	}
	if d.Log == nil {
		d.Log = log.Nop()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	o := &Ops{d: d, redactor: token.NewRedactor()}
	if d.Client.Redactor == nil {
		o.d.Client.Redactor = o.redactor
	}
	return o, nil
}

// env reads the environment the way the client does.
func (o *Ops) env(name string) string {
	if o.d.Client.Env != nil {
		return o.d.Client.Env(name)
	}
	return os.Getenv(name)
}

// budget is the time one request of the operator may take: the timeout of one
// request of the client plus 15 seconds (45 seconds by default).
func (o *Ops) budget() time.Duration {
	d := o.d.Client.Timeout
	if d <= 0 {
		d = client.DefaultTimeout
	}
	if v, set, err := client.ParseTimeout(o.env(client.EnvRequestTimeout)); err == nil && set {
		d = v
	}
	return d + requestMargin
}

// apiHost is the host the token is locked to when it is saved: the host of the
// base address in effect (the override of the process, else the default).
func (o *Ops) apiHost() string {
	base, _, err := client.ParseBaseURL(o.env(client.EnvAPIURL))
	if err != nil || base == nil {
		return token.DefaultAPIHost
	}
	return base.Hostname()
}

// scope puts the tenant of the key into the context (the cloud stores read it
// from there; locally the key is not a tenant and the stores ignore it) and
// bounds the operation by its budget.
func (o *Ops) scope(ctx context.Context, key string, withBudget bool) (context.Context, context.CancelFunc) {
	ctx = store.WithTenant(ctx, key)
	if withBudget {
		return context.WithTimeout(ctx, o.budget())
	}
	return ctx, func() {}
}

// tokens returns the token manager of the key.
func (o *Ops) tokens(key string) (*token.Manager, error) {
	if o.d.Secrets == nil {
		return nil, token.ErrSecretsUnavailable
	}
	return token.New(o.d.Secrets, o.d.Sealer, key, token.WithRedactor(o.redactor), token.WithClock(o.d.Now))
}

// newClient builds the client of one operation.
func (o *Ops) newClient(opener token.Opener) client.ProjectAPI {
	if o.d.NewClient != nil {
		return o.d.NewClient(opener)
	}
	opts := o.d.Client
	if opts.Now == nil {
		opts.Now = o.d.Now
	}
	return client.New(opener, opts)
}

// closeClient releases the connections of a client that has something to
// release.
func closeClient(c client.ProjectAPI) {
	if cl, ok := c.(interface{ Close() }); ok {
		cl.Close()
	}
}

// board resolves the native board of the key.
func (o *Ops) board(key string) native.BoardStore {
	if o.d.Boards == nil {
		return nil
	}
	return o.d.Boards(key)
}
