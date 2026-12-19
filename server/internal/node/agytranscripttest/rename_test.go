//go:build !windows

package agytranscripttest_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyPaneRenameViaCompanion(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "agy-ren-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("HERDR_CONFIG_PATH", "")
	agyDir := filepath.Join(dir, "agy")
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agyDir)

	const (
		paneID = "w1:p1"
		rowID  = "agy-w1-p1"
		convID = "aaaaaaaa-1111-4222-8333-444444444444"
	)

	var (
		mu       sync.Mutex
		bound    bool
		prompted int
	)
	sock := filepath.Join(dir, "herdr.sock")
	t.Setenv("HERDR_SOCKET_PATH", sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var herdrWG sync.WaitGroup
	herdrWG.Add(1)
	go func() {
		defer herdrWG.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     any    `json:"id"`
					Method string `json:"method"`
				}
				if json.Unmarshal(line, &req) != nil {
					return
				}
				var result any = map[string]any{}
				switch req.Method {
				case "agent.prompt":
					mu.Lock()
					prompted++
					mu.Unlock()
				case "session.snapshot":
					mu.Lock()
					isBound := bound
					mu.Unlock()
					agent := map[string]any{
						"agent":                   "agy",
						"agent_status":            proto.StatusIdle,
						"pane_id":                 paneID,
						"tab_id":                  "w1:t1",
						"workspace_id":            "w1",
						"cwd":                     dir,
						"terminal_title_stripped": "agy",
						"terminal_title":          "agy",
					}
					if isBound {
						agent["agent_session"] = map[string]any{
							"kind":   "id",
							"value":  convID,
							"source": "herdr:antigravity_cli",
							"agent":  "agy",
						}
					}
					result = map[string]any{
						"snapshot": map[string]any{
							"workspaces": []any{}, "tabs": []any{}, "panes": []any{},
							"agents": []any{agent},
						},
					}
				}
				b, _ := json.Marshal(map[string]any{"id": req.ID, "result": result})
				_, _ = conn.Write(append(b, '\n'))
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		herdrWG.Wait()
	})

	cfg := node.LocalConfig{
		DataDir:     dir,
		AttachPath:  filepath.Join(dir, "a.sock"),
		HookPath:    filepath.Join(dir, "k.sock"),
		RuntimePath: filepath.Join(dir, "r.sock"),
	}
	ctx, cancel := context.WithCancel(t.Context())
	transport, err := node.OpenResidentTransport(ctx, cfg)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	rh := node.NewRuntimeHost("test", cfg.DataDir, cfg.RuntimePath)
	c1, c2 := net.Pipe()
	extra := make(chan net.Conn, 1)
	extra <- c1
	doneAttach := make(chan struct{})
	go func() {
		defer close(doneAttach)
		_ = node.AttachWithTransport(ctx, func() (*node.Node, error) { return node.New("test") }, extra, rh, transport)
	}()

	hub := rpc.New("hub", c2)
	hub.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "state.load" {
			return map[string]any{"sessions": map[string]any{}}, nil
		}
		return map[string]any{}, nil
	}
	doneHub := make(chan struct{})
	go func() {
		defer close(doneHub)
		_ = hub.Serve(ctx, c2)
	}()
	t.Cleanup(func() {
		cancel()
		_ = c1.Close()
		_ = c2.Close()
		transport.Close()
		<-doneAttach
		<-doneHub
	})

	call := func(method string, params, out any) error {
		callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		return hub.Call(callCtx, method, params, out)
	}
	rowOf := func() proto.Session {
		t.Helper()
		var res struct {
			Sessions []proto.Session `json:"sessions"`
		}
		if err := call("sessions.list", struct{}{}, &res); err != nil {
			t.Fatalf("sessions.list: %v", err)
		}
		for _, s := range res.Sessions {
			if s.SessionID == rowID {
				return s
			}
		}
		t.Fatalf("row %s not found in %+v", rowID, res.Sessions)
		return proto.Session{}
	}

	// Unbound pane: rename capability is nil and title rename fails without typing /rename into Herdr.
	if row := rowOf(); row.Capabilities == nil || row.Capabilities.Rename != nil {
		t.Fatalf("unbound capabilities = %+v, want nil Rename", row.Capabilities)
	}
	if err := call("session.rename", map[string]any{"session_id": rowID, "title": "Should Fail"}, &struct{}{}); err == nil {
		t.Fatal("expected error renaming unbound agy pane")
	}

	// Bound pane without companion: still refuses and never types into Herdr.
	mu.Lock()
	bound = true
	mu.Unlock()
	if row := rowOf(); row.Capabilities == nil || row.Capabilities.Rename != nil {
		t.Fatalf("bound no-companion capabilities = %+v, want nil Rename", row.Capabilities)
	}
	if err := call("session.rename", map[string]any{"session_id": rowID, "title": "No Companion"}, &struct{}{}); err == nil {
		t.Fatal("expected error renaming agy pane without companion")
	}

	// Dial fake rename-capable Antigravity companion over runtime.sock.
	rtConn, err := net.Dial("unix", cfg.RuntimePath)
	if err != nil {
		t.Fatalf("dial runtime.sock: %v", err)
	}
	rtPeer := rpc.New("fake-agy", rtConn)
	var (
		rtMu    sync.Mutex
		renames []struct {
			SessionID string `json:"session_id"`
			Title     string `json:"title"`
		}
	)
	rtPeer.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method == "session.rename" {
			var p struct {
				SessionID string `json:"session_id"`
				Title     string `json:"title"`
			}
			_ = json.Unmarshal(params, &p)
			rtMu.Lock()
			renames = append(renames, p)
			rtMu.Unlock()
		}
		return map[string]any{"ok": true}, nil
	}
	rtCtx, rtCancel := context.WithCancel(ctx)
	go func() { _ = rtPeer.Serve(rtCtx, rtConn) }()
	t.Cleanup(func() { rtCancel(); _ = rtConn.Close() })

	var helloRes map[string]any
	if err := rtPeer.Call(rtCtx, "runtime.hello", map[string]any{
		"runtime": "agy",
		"agent":   "agy",
		"name":    "Antigravity",
		"caps":    map[string]any{"rename": true},
	}, &helloRes); err != nil {
		t.Fatalf("runtime.hello: %v", err)
	}
	_ = rtPeer.Notify("runtime.sessions", map[string]any{
		"sessions": []map[string]any{{
			"session_id": "agy-" + convID,
			"agent":      "agy",
			"cwd":        dir,
			"status":     "idle",
			"title":      "Greeting and quick hello",
		}},
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		row := rowOf()
		if row.Capabilities != nil && row.Capabilities.Rename != nil && *row.Capabilities.Rename {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for Capabilities.Rename=true; last row = %+v", row)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Rename to the workspace folder basename (would otherwise look like an untitled stand-in).
	folderName := filepath.Base(dir)
	if err := call("session.rename", map[string]any{"session_id": rowID, "title": "  " + folderName + "  "}, &struct{}{}); err != nil {
		t.Fatalf("session.rename bound agy pane: %v", err)
	}
	mu.Lock()
	gotPrompted := prompted
	mu.Unlock()
	if gotPrompted != 0 {
		t.Fatalf("agy rename unexpectedly typed into Herdr pane (%d times)", gotPrompted)
	}
	rtMu.Lock()
	gotRenames := append([]struct {
		SessionID string `json:"session_id"`
		Title     string `json:"title"`
	}(nil), renames...)
	rtMu.Unlock()
	if len(gotRenames) != 1 || gotRenames[0].SessionID != "agy-"+convID || gotRenames[0].Title != folderName {
		t.Fatalf("companion renames = %+v, want [{agy-%s %q}]", gotRenames, convID, folderName)
	}
	if row := rowOf(); row.Title != folderName || !row.TitleManual || row.TitleSource != proto.TitleSourceManual {
		t.Fatalf("renamed agy pane row = (%q, manual=%v, source=%q), want (%q, true, manual)", row.Title, row.TitleManual, row.TitleSource, folderName)
	}
}
