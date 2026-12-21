package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arketov/iterion/pkg/dispatcher/native"
	iterlog "github.com/arketov/iterion/pkg/log"
	"github.com/arketov/iterion/pkg/secrets"
	weekbinding "github.com/arketov/iterion/pkg/weeek/binding"
)

// The point of connection of the WEEEK sync in the server: one field of the
// configuration, one call next to the start of the GitHub sync in each of the
// two launch paths. The worker runs only when the field is set, never in the
// recovery-passive mode and never in a superseded generation, and stops with
// the other background loops.

type weeekSyncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *weeekSyncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *weeekSyncLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

const weeekStarted = "WEEEK board sync worker started"

// weeekConfig is a local configuration with the native board and the layered
// local secrets; withBindings sets the one field the integration adds.
func weeekConfig(t *testing.T, withBindings bool, mutate func(*Config)) Config {
	t.Helper()
	board, err := native.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("native store: %v", err)
	}
	layered, err := secrets.NewLocalLayeredStore(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("local secrets: %v", err)
	}
	cfg := Config{DisableAuth: true, WorkDir: t.TempDir(), StoreDir: t.TempDir(), NativeTrackerStore: board, GenericSecrets: layered}
	if withBindings {
		cfg.WeeekBindings = weekbinding.NewMemoryStore()
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return cfg
}

// weeekServer builds the server of weeekConfig, shut down at the end of the
// test.
func weeekServer(t *testing.T, withBindings bool, mutate func(*Config)) (*Server, *weeekSyncLog) {
	t.Helper()
	sink := &weeekSyncLog{}
	srv := New(weeekConfig(t, withBindings, mutate), iterlog.New(iterlog.LevelInfo, sink))
	shutdownOnCleanup(t, srv)
	return srv, sink
}

func hasWeeekWorker(srv *Server) bool {
	srv.bgMu.Lock()
	defer srv.bgMu.Unlock()
	for _, w := range srv.bgWorkers {
		if w.name == "server.weeekSync" {
			return true
		}
	}
	return false
}

// Without the binding store there is no worker: the field is the switch.
func TestStartWeeekSync_WithoutTheBindingStoreNoWorkerStarts(t *testing.T) {
	srv, sink := weeekServer(t, false, nil)
	if err := srv.StartEmbedded(); err != nil {
		t.Fatalf("StartEmbedded: %v", err)
	}
	if hasWeeekWorker(srv) || strings.Contains(sink.text(), weeekStarted) || strings.Contains(sink.text(), "WEEEK sync not started") {
		t.Fatalf("a worker started (or complained) without a binding store: %q", sink.text())
	}
}

// With the field set, the embedded start (the host of local projects) starts
// the worker in the set of loops the server joins at its stop.
func TestStartWeeekSync_TheEmbeddedStartStartsTheWorkerAmongTheJoinedLoops(t *testing.T) {
	srv, sink := weeekServer(t, true, nil)
	if err := srv.StartEmbedded(); err != nil {
		t.Fatalf("StartEmbedded: %v", err)
	}
	if !hasWeeekWorker(srv) || !strings.Contains(sink.text(), weeekStarted) {
		t.Fatalf("the worker did not start (registered %v): %q", hasWeeekWorker(srv), sink.text())
	}
	// The stop is the general one: the worker is among the loops the server
	// joins at its shutdown (the cleanup of this test is that shutdown), and its
	// context is the one the server cancels.
}

// The recovery-passive mode of the local studio runs no autonomous worker.
func TestStartWeeekSync_RecoveryPassiveStartsNoWorker(t *testing.T) {
	srv, sink := weeekServer(t, true, func(c *Config) { c.RecoveryPassive = true })
	if err := srv.StartEmbedded(); err != nil {
		t.Fatalf("StartEmbedded: %v", err)
	}
	if hasWeeekWorker(srv) || strings.Contains(sink.text(), weeekStarted) {
		t.Fatalf("a worker started in the recovery-passive mode: %q", sink.text())
	}
}

// A superseded generation starts no background worker at all.
func TestStartWeeekSync_ASupersededGenerationStartsNoWorker(t *testing.T) {
	srv, sink := weeekServer(t, true, func(c *Config) { c.Superseded = true })
	if err := srv.StartEmbedded(); err == nil {
		t.Fatal("a superseded runtime was embedded")
	}
	if hasWeeekWorker(srv) || strings.Contains(sink.text(), weeekStarted) {
		t.Fatalf("a worker started in a superseded generation: %q", sink.text())
	}
}

// Negative control of the three above: the same server with the field set and
// nothing that forbids it does start the worker.
func TestStartWeeekSync_TheControlServerStartsTheWorker(t *testing.T) {
	srv, _ := weeekServer(t, true, nil)
	srv.startWeeekSync()
	if !hasWeeekWorker(srv) {
		t.Fatal("startWeeekSync with the field set started no worker")
	}
}

// With no native board or no secret store of the server the worker is not
// started — and says so once — rather than running over nothing.
func TestStartWeeekSync_WithoutTheSeamsItSaysSoAndStartsNothing(t *testing.T) {
	srv, sink := weeekServer(t, true, func(c *Config) { c.NativeTrackerStore = nil })
	srv.startWeeekSync()
	if hasWeeekWorker(srv) {
		t.Fatal("a worker started with no native board")
	}
	if !strings.Contains(sink.text(), "WEEEK sync not started") {
		t.Fatalf("no explanation: %q", sink.text())
	}
}

// The seams of the local mode: the one native store whatever the key, and the
// secrets file of the project (not the machine-wide one).
func TestWeeekSeams_LocalModeUsesTheCatalogBoardAndTheProjectSecretFile(t *testing.T) {
	srv, _ := weeekServer(t, true, nil)
	boards, store := srv.weeekSeams()
	if boards == nil || store == nil {
		t.Fatal("the local seams are not resolved")
	}
	if boards("local") == nil || boards("any other key") == nil {
		t.Fatal("the local board does not answer every key")
	}
	project, ok := srv.localSecrets.Project()
	if !ok {
		t.Fatal("test setup: the layered store has no project layer")
	}
	if store != project {
		t.Fatalf("the token lives in %T, want the project file store", store)
	}
}

// serveFull starts the server through the full path (ListenAndServe) and
// returns once the first request has been served: the background services are
// started before Serve begins, so the state is final by then. stop shuts the
// server down and waits for the listener to return.
func serveFull(t *testing.T, mutate func(*Config)) (srv *Server, sink *weeekSyncLog, stop func()) {
	t.Helper()
	sink = &weeekSyncLog{}
	cfg := weeekConfig(t, true, func(c *Config) {
		c.Bind, c.Port = "127.0.0.1", 0
		if mutate != nil {
			mutate(c)
		}
	})
	srv = New(cfg, iterlog.New(iterlog.LevelInfo, sink))
	booted := make(chan struct{})
	if cfg.Superseded {
		// A superseded generation replaces the handler by its diagnostics and
		// starts nothing: there is no startup to wait for.
		close(booted)
	} else {
		markBooted := sync.OnceFunc(func() { close(booted) })
		handler := srv.server.Handler
		srv.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			markBooted()
			handler.ServeHTTP(w, r)
		})
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	addr := srv.Addr()
	if addr == "" {
		t.Fatal("the server did not bind")
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get("http://" + addr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = resp.Body.Close()
	<-booted
	return srv, sink, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("ListenAndServe: %v", err)
		}
	}
}

// The other launch path: a full start starts the worker next to the GitHub
// sync, and the same server stops it with the other loops.
func TestStartWeeekSync_TheFullStartStartsTheWorker(t *testing.T) {
	srv, sink, stop := serveFull(t, nil)
	defer stop()
	if !hasWeeekWorker(srv) || !strings.Contains(sink.text(), weeekStarted) {
		t.Fatalf("the full start did not start the worker: %q", sink.text())
	}
}

// A superseded generation parks and serves diagnostics: no worker, in the full
// path either.
func TestStartWeeekSync_ASupersededGenerationOfTheFullStartRunsNoWorker(t *testing.T) {
	srv, sink, stop := serveFull(t, func(c *Config) { c.Superseded = true })
	defer stop()
	if hasWeeekWorker(srv) || strings.Contains(sink.text(), weeekStarted) {
		t.Fatalf("a worker started in a superseded generation: %q", sink.text())
	}
}
