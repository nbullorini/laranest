package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeAPI answers like the daemon for the calls under test.
func fakeAPI(t *testing.T) *httptest.Server {
	var polls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/apps", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"shop","url":"https://shop.localhost","state":"running","php_version":"8.4",
			"detection":{"laravel_version":"12.1.0"},"procs":[{"name":"web","state":"running"}],
			"warnings":[{"level":"info","code":"storage_link"},{"level":"error","code":"db_down"}]}]`))
	})
	mux.HandleFunc("POST /api/apps/shop/commands", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["line"] == "php artisan fail" {
			w.Write([]byte(`{"id":"c2","status":"running"}`))
			return
		}
		if body["line"] != "php artisan migrate" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			w.Write([]byte(`{"error":"only php, composer, npm, npx, node commands can run from the panel"}`))
			return
		}
		w.Write([]byte(`{"id":"c1","status":"running"}`))
	})
	mux.HandleFunc("GET /api/apps/shop/commands/c1", func(w http.ResponseWriter, r *http.Request) {
		if polls.Add(1) < 2 {
			w.Write([]byte(`{"id":"c1","status":"running","output":"Migrating…"}`))
			return
		}
		w.Write([]byte(`{"id":"c1","status":"ok","exit_code":0,"output":"Migrating… DONE"}`))
	})
	mux.HandleFunc("GET /api/apps/shop/commands/c2", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":"c2","status":"failed","exit_code":1,"output":"SQLSTATE[HY000] Connection refused"}`))
	})
	// A slow journal: the backlog starts after a second, then stays open.
	mux.HandleFunc("GET /api/apps/shop/logs/web", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(time.Second)
		for i := range 3 {
			fmt.Fprintf(w, "data: {\"time\":\"2026-01-01T10:00:00Z\",\"stream\":\"out\",\"text\":\"line %d\"}\n\n", i)
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	// A stream cut mid-chunk.
	mux.HandleFunc("GET /api/apps/shop/logs/queue", func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n20\r\n: ping"))
		conn.Close()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func connect(t *testing.T) *mcp.ClientSession {
	api := fakeAPI(t)
	s := newServer(&client{base: api.URL + "/api", http: api.Client()})
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func text(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestTools(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]*mcp.Tool{}
	for _, tool := range tools.Tools {
		have[tool.Name] = tool
	}
	for _, name := range []string{"list_apps", "get_app", "add_app", "update_app", "remove_app", "start_app",
		"stop_app", "run_command", "get_logs", "fix_warning", "set_env", "find_projects", "inspect_project"} {
		if have[name] == nil {
			t.Errorf("missing tool %s", name)
		}
	}
	if a := have["list_apps"].Annotations; a == nil || !a.ReadOnlyHint {
		t.Error("list_apps must be read-only")
	}
	if a := have["remove_app"].Annotations; a == nil || a.DestructiveHint == nil || !*a.DestructiveHint {
		t.Error("remove_app must be marked destructive")
	}
}

func TestListAppsSummary(t *testing.T) {
	cs := connect(t)
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_apps"})
	if err != nil {
		t.Fatal(err)
	}
	var apps []map[string]any
	if err := json.Unmarshal([]byte(text(t, r)), &apps); err != nil {
		t.Fatal(err)
	}
	a := apps[0]
	if a["id"] != "shop" || a["laravel"] != "12.1.0" || a["warnings"] != float64(1) {
		t.Errorf("summary = %v (info warnings don't count)", a)
	}
}

func TestRunCommandWaits(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "run_command",
		Arguments: map[string]any{"id": "shop", "command": "php artisan migrate"}})
	if err != nil {
		t.Fatal(err)
	}
	if out := text(t, r); r.IsError || !strings.Contains(out, `"status": "ok"`) || !strings.Contains(out, "DONE") {
		t.Errorf("want the finished command, got %s", out)
	}
	r, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "run_command",
		Arguments: map[string]any{"id": "shop", "command": "rm -rf /"}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsError || !strings.Contains(text(t, r), "only php") {
		t.Errorf("want the API's refusal as a tool error, got %s", text(t, r))
	}
}

func TestFailedCommandIsError(t *testing.T) {
	cs := connect(t)
	ctx := context.Background()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "run_command",
		Arguments: map[string]any{"id": "shop", "command": "php artisan fail"}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsError || !strings.Contains(text(t, r), "Connection refused") {
		t.Errorf("want a tool error with the output, got %v %s", r.IsError, text(t, r))
	}
	r, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_command",
		Arguments: map[string]any{"id": "shop", "command_id": "c2"}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsError || !strings.Contains(text(t, r), "Connection refused") {
		t.Errorf("get_command: want a tool error with the output, got %v %s", r.IsError, text(t, r))
	}
	r, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_command",
		Arguments: map[string]any{"id": "shop", "command_id": "c1"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.IsError {
		t.Errorf("get_command on a finished/running command isn't an error: %s", text(t, r))
	}
}

func TestLogsWaitsForSlowJournal(t *testing.T) {
	cs := connect(t)
	start := time.Now()
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_logs",
		Arguments: map[string]any{"id": "shop", "process": "web"}})
	if err != nil {
		t.Fatal(err)
	}
	out := text(t, r)
	if r.IsError || !strings.Contains(out, "line 0") || !strings.Contains(out, "line 2") {
		t.Errorf("want the backlog, got %s", out)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %s: should stop once the backlog goes idle", d)
	}
}

func TestLogsReadError(t *testing.T) {
	cs := connect(t)
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_logs",
		Arguments: map[string]any{"id": "shop", "process": "queue"}})
	if err != nil {
		t.Fatal(err)
	}
	if out := text(t, r); !r.IsError || strings.Contains(out, "No output yet") {
		t.Errorf("want a read error, got %v %s", r.IsError, out)
	}
}
