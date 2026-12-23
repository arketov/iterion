// Package weeek is the assembly of the WEEEK board sync: from the few things
// the points of connection of the shared code hand over, it builds the worker
// (pkg/weeek/worker) and the pass it runs (pkg/weeek/reconcile) over the
// WEEEK client (pkg/weeek/client) and the token record (pkg/weeek/token).
// Architecture spec, "Раскладка пакетов" and "Что передаёт точка подключения".
//
// The shared code (pkg/server, pkg/cli, cmd/iterion) is the only code outside
// this tree that may import it, and it hands over exactly: the binding store,
// the store of the cards of the native board of a team, the sealed secrets of
// the team, the clock and the log of the server and the identifier of the
// replica. Nothing here is a branch of the engine: the sync is a consumer of
// the existing seams, not a variant of one.
//
// Off by default (ФТ-1): the assembly builds no client. A client exists only
// inside a pass, and a pass exists only for an enabled binding, so a server
// without a binding starts, ticks and stops with no call to WEEEK.
package weeek

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	"github.com/arketov/iterion/pkg/store"
	"github.com/arketov/iterion/pkg/weeek/binding"
	"github.com/arketov/iterion/pkg/weeek/client"
	"github.com/arketov/iterion/pkg/weeek/reconcile"
	"github.com/arketov/iterion/pkg/weeek/token"
	"github.com/arketov/iterion/pkg/weeek/worker"
)

// Deps are the things the point of connection hands over.
type Deps struct {
	// Bindings is the binding store: Mongo in the cloud, a file locally.
	Bindings binding.Store
	// Boards returns the store of the cards of the native board of the team
	// the binding key names (the cloud: the board of the team; locally: the
	// one store of the catalog, whatever the key), or nil when there is none.
	// The declaration of the board (states and terminal states) is read from
	// it as well: there is no separate input.
	Boards func(key string) native.BoardStore
	// Secrets and Sealer are the sealed secrets of the team: the token record
	// lives there (cloud: the team's secret store; locally: the project file).
	// A nil Sealer is the state "no sealing mechanism": a pass then ends with
	// the error secrets_unavailable and no request.
	Secrets token.Store
	Sealer  secrets.Sealer
	// Log is the log of the server. A line of the pass is written through a
	// fork of it that masks the token values the passes opened.
	Log *log.Logger
	// Now is the clock of the server (time.Now by default); Sleep waits
	// between ticks (a timer by default). Tests move a clock through both.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
	// ReplicaID is the identifier of this process among the replicas, as the
	// other elected nets of the server use it.
	ReplicaID string

	// Client tunes the clients of the passes. Production leaves it zero (the
	// environment of the process); tests point it at the fake server.
	Client client.Options
}

// Service is the sync of one process: one worker over all the bindings of the
// process.
type Service struct {
	worker *worker.Worker
	runner *passRunner
}

// New builds the sync. It builds no client and makes no request.
func New(d Deps) (*Service, error) {
	switch {
	case d.Bindings == nil:
		return nil, errors.New("weeek: the binding store is required")
	case d.Boards == nil:
		return nil, errors.New("weeek: the native board resolver is required")
	case d.Secrets == nil:
		return nil, errors.New("weeek: the secret store is required")
	case d.ReplicaID == "":
		return nil, errors.New("weeek: the replica identifier is required")
	}
	if d.Log == nil {
		d.Log = log.Nop()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	r := &passRunner{d: d, redactor: token.NewRedactor()}
	w, err := worker.New(worker.Config{
		Store: d.Bindings, Runner: r, ReplicaID: d.ReplicaID, Log: d.Log, Now: d.Now, Sleep: d.Sleep,
		Lease: passLease,
	})
	if err != nil {
		return nil, err
	}
	return &Service{worker: w, runner: r}, nil
}

// passLease is the length of the lease of the next claim, read from the
// environment at every claim. A wrong value claims for the default length; the
// pass then ends with the error that names the variable.
func passLease() time.Duration {
	d, _ := reconcile.ParsePassLease(os.Getenv(reconcile.EnvPassLease))
	return d
}

// Run is the loop of the worker; it blocks until ctx ends. The point of
// connection starts it through the stop mechanism of the server.
func (s *Service) Run(ctx context.Context) { s.worker.Run(ctx) }

// Tick runs one sweep of the worker and returns the number of passes it
// started (tests drive the sweeps by hand).
func (s *Service) Tick(ctx context.Context) int { return s.worker.Tick(ctx) }

// ClientsBuilt is the number of WEEEK clients the passes of this process
// created: 0 until a pass of an enabled binding runs.
func (s *Service) ClientsBuilt() int64 { return s.runner.built.Load() }

// passRunner is the worker's "run a pass": it wires the pass of one binding
// from the stores of its team. It keeps nothing between passes but the
// redactor, which must know every token value the process ever opened.
type passRunner struct {
	d        Deps
	redactor *token.Redactor
	built    atomic.Int64
}

// Run implements worker.Runner.
func (p *passRunner) Run(ctx context.Context, claimed binding.Binding) {
	key := claimed.TeamID
	board := p.d.Boards(key)
	if board == nil {
		p.d.Log.Warn("weeek sync: team=%s project=%d no native board for the team; the pass is dropped", key, claimed.ProjectID)
		return
	}
	tokens, err := token.New(p.d.Secrets, p.d.Sealer, key, token.WithRedactor(p.redactor))
	if err != nil {
		p.d.Log.Warn("weeek sync: team=%s project=%d the token record cannot be opened: %v", key, claimed.ProjectID, err)
		return
	}
	rec, err := reconcile.New(reconcile.Deps{
		Store: p.d.Bindings, Native: board, Tokens: tokens, NewClient: p.newClient,
		Log: p.d.Log, Redactor: p.redactor, Now: p.d.Now, Steps: reconcile.PassSteps(),
	})
	if err != nil {
		p.d.Log.Error("weeek sync: team=%s project=%d the pass cannot be built: %v", key, claimed.ProjectID, err)
		return
	}
	// The cloud stores of the team read the tenant from the context; the
	// binding key of the cloud is the team. Locally the key is not a tenant
	// and the stores ignore it.
	rec.Run(store.WithTenant(ctx, key), claimed)
}

// newClient builds the client of one pass. It is called inside the pass, after
// the declaration of the native board was read.
func (p *passRunner) newClient(opener token.Opener) client.ProjectAPI {
	p.built.Add(1)
	o := p.d.Client
	o.Redactor = p.redactor
	if o.Now == nil {
		o.Now = p.d.Now
	}
	return client.New(opener, o)
}
