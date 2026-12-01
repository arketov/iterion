package weeek

import (
	"github.com/arketov/iterion/pkg/weeek/api"
	"github.com/arketov/iterion/pkg/weeek/ops"
)

// Mount builds the operations of the binding over the same stores the worker
// reads and mounts the REST handlers R1…R10 on the registrar the point of
// connection gives (architecture spec, "Что подключается в общем коде",
// point 3). env carries the functions of the shared code — the sign-in, the
// rights, the writers of the answer and of the error, the audit line — and
// everything of it but Ops, which this function sets.
//
// Only the binding store is required: a server whose native board or secret
// store is not available still mounts the routes, and the operations that need
// the missing seam answer with the errors of the catalog (native_board_
// unavailable, secrets_unavailable). Mounting builds no WEEEK client and makes
// no request (ФТ-1).
func Mount(d Deps, env api.Deps, mux api.Registrar) error {
	o, err := ops.New(ops.Deps{
		Bindings: d.Bindings, Boards: d.Boards, Secrets: d.Secrets, Sealer: d.Sealer,
		Log: d.Log, Now: d.Now, Client: d.Client,
	})
	if err != nil {
		return err
	}
	env.Ops = o
	api.New(env).Mount(mux)
	return nil
}
