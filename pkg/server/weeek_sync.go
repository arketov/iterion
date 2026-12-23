package server

import (
	"github.com/arketov/iterion/pkg/dispatcher/native"
	"github.com/arketov/iterion/pkg/weeek"
	"github.com/arketov/iterion/pkg/weeek/token"
)

// startWeeekSync launches the worker of the WEEEK board sync next to the
// worker of the GitHub sync, in both launch paths. The one call of the shared
// code that names the integration at start: everything else is inside
// pkg/weeek.
//
// Off unless Config.WeeekBindings is wired: with no binding store there is no
// worker. The worker is also not started where the caller never reaches this
// line — the recovery-passive mode of the local studio and a superseded
// generation return before the background services start. Stopping it is the
// general mechanism of the server (goUntilShutdown): its context ends and the
// loop is part of the common wait.
//
// Starting it makes no request to WEEEK: the worker only reads the binding
// store, and a WEEEK client exists only inside the pass of an enabled
// binding.
func (s *Server) startWeeekSync() {
	if s == nil || s.cfg.WeeekBindings == nil {
		return
	}
	boards, secretStore := s.weeekSeams()
	if boards == nil || secretStore == nil {
		if s.logger != nil {
			s.logger.Warn("server: WEEEK sync not started — the native board or the secret store of this server is not available")
		}
		return
	}
	svc, err := weeek.New(weeek.Deps{
		Bindings:  s.cfg.WeeekBindings,
		Boards:    boards,
		Secrets:   secretStore,
		Sealer:    s.sealer,
		Log:       s.logger,
		ReplicaID: s.replicaID,
	})
	if err != nil {
		if s.logger != nil {
			s.logger.Error("server: WEEEK sync not started: %v", err)
		}
		return
	}
	s.goUntilShutdown("server.weeekSync", svc.Run)
	if s.logger != nil {
		s.logger.Info("server: WEEEK board sync worker started (per-binding interval, elected per binding)")
	}
}

// weeekSeams resolves, from the fields the server already has, the two seams
// the sync reads through: the store of the cards of a team's native board and
// the sealed secret store its token record lives in. In the cloud they are
// the board of the team and the shared generic-secret store (the tenant comes
// in the context of the pass); locally they are the one native store of the
// catalog and the secrets file of the project (never the machine-wide layer:
// a token of one project must not stand in for another's).
func (s *Server) weeekSeams() (func(key string) native.BoardStore, token.Store) {
	switch {
	case s.cfg.CloudBoardFor != nil && s.genericSecrets != nil:
		cloudBoard := s.cfg.CloudBoardFor
		return func(key string) native.BoardStore {
			if b := cloudBoard(key); b != nil {
				return b
			}
			return nil
		}, s.genericSecrets
	case s.cfg.NativeTrackerStore != nil && s.localSecrets != nil:
		local := s.cfg.NativeTrackerStore
		secretStore := token.Store(s.localSecrets.Global())
		if p, ok := s.localSecrets.Project(); ok {
			secretStore = p
		}
		return func(string) native.BoardStore { return local }, secretStore
	}
	return nil, nil
}
