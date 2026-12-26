package model_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arketov/iterion/pkg/backend/delegate"
	"github.com/arketov/iterion/pkg/backend/mcp"
	"github.com/arketov/iterion/pkg/backend/model"
	"github.com/arketov/iterion/pkg/backend/tool"
	"github.com/arketov/iterion/pkg/dsl/ir"
	"github.com/arketov/iterion/pkg/sandbox"
)

// recordingClaw stands for claw and keeps the answerer's task.
type recordingClaw struct{ tasks []delegate.Task }

func (c *recordingClaw) Execute(_ context.Context, task delegate.Task) (delegate.Result, error) {
	c.tasks = append(c.tasks, task)
	return delegate.Result{BackendName: delegate.BackendClaw,
		Output: map[string]any{delegate.AskUserQuestionKey: "postgres"}}, nil
}

func (*recordingClaw) AssessFork(delegate.ForkSource) string { return "" }

func (*recordingClaw) ForkConversation(context.Context, string, delegate.ForkSource) (func(), error) {
	return func() {}, nil
}

// probeTransport counts the requests to the probe server and serves none.
type probeTransport struct{ contacted atomic.Int32 }

func (p *probeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "probe.invalid" {
		p.contacted.Add(1)
	}
	return nil, errors.New("no network in this test")
}

// idleSandbox is a live sandbox nothing is run in.
type idleSandbox struct{ sandbox.Run }

func (idleSandbox) Driver() string { return "docker" }

// The node holds a board grant and an MCP server, under a sandbox whose board
// endpoint is served: the answerer's task carries neither, and nothing is
// started or announced for it.
func TestAnswererAgent_TakesNoBoardGrantAndStartsNoMCPServer(t *testing.T) {
	a := newAgentAnswer(t, append([]string{"capabilities: [board.read]"}, allNodeTools...)...)

	// newAgentAnswer's own cleanup puts the original transport back.
	probe := &probeTransport{}
	http.DefaultTransport = probe
	manager := mcp.NewManager(map[string]*mcp.ServerConfig{
		"probe": {Name: "probe", Transport: mcp.TransportHTTP, URL: "http://probe.invalid/mcp", Origin: mcp.OriginPlugin},
	}, mcp.WithStartPolicy(mcp.StartAllServers))
	t.Cleanup(func() { _ = manager.Close() })
	node := a.rig.Workflow.Nodes["worker"].(*ir.AgentNode)
	node.ActiveMCPServers = []string{"probe"}

	claw := &recordingClaw{}
	backends := delegate.NewRegistry()
	backends.Register(delegate.BackendClaw, claw)
	var minted atomic.Int32
	a.rig.ExecutorOptions = []model.ClawExecutorOption{
		model.WithBackendRegistry(backends),
		model.WithMCPManager(manager),
		model.WithBoardRegister(func([]string, string) string {
			minted.Add(1)
			return "grant"
		}),
	}
	executor := a.rig.Executor()
	executor.SetSandbox(idleSandbox{})
	executor.SetBoardEndpoint("http://board.invalid/api/v1/mcp/board")

	var announced atomic.Int32
	ctx := model.WithAskChannelSink(context.Background(), func(string, delegate.AskChannelCase) error {
		announced.Add(1)
		return nil
	})
	got := executor.Answer(ctx, a.request(ir.InteractionLLM))
	if got.Outcome != model.AnswerAnswered {
		t.Fatalf("outcome = %q (%v)", got.Outcome, got.Err)
	}

	if len(claw.tasks) != 1 {
		t.Fatalf("answerer tasks = %d, want 1", len(claw.tasks))
	}
	task := claw.tasks[0]
	if task.BoardRunToken != "" || task.BoardHTTPEndpoint != "" || minted.Load() != 0 {
		t.Errorf("board grant: token %q, endpoint %q, minted %d", task.BoardRunToken, task.BoardHTTPEndpoint, minted.Load())
	}
	if task.Capabilities != nil || task.MCPServers != nil || !task.MCPInheritDisabled {
		t.Errorf("grants and servers = %v, %v, inherit disabled %v", task.Capabilities, task.MCPServers, task.MCPInheritDisabled)
	}
	if len(task.ToolDefs) == 0 {
		t.Error("the task carries no tool definition")
	}
	for _, def := range task.ToolDefs {
		if strings.HasPrefix(def.Name, "mcp") {
			t.Errorf("the task defines %q", def.Name)
		}
	}
	if n := probe.contacted.Load(); n != 0 {
		t.Errorf("the MCP server was contacted %d times for the answerer", n)
	}
	if n := announced.Load(); n != 0 {
		t.Errorf("ask_channel_unavailable was announced %d times", n)
	}

	// The same server is one the manager does start: what stayed at zero above
	// would have counted.
	_ = manager.EnsureServers(context.Background(), tool.NewRegistry(), []string{"probe"})
	if probe.contacted.Load() == 0 {
		t.Error("the probe saw no start, so it proves nothing")
	}
}
