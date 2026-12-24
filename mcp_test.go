//go:build integration

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func stdioCommand(ctx context.Context, t *testing.T) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Use the current executable, never argv[0] or a command from the fixture.
	if !filepath.IsAbs(exe) {
		t.Fatal("expected absolute test executable")
	}
	return exec.CommandContext(ctx, exe, "-test.run=^TestStdioProcess$")
}

func TestStdioProcess(t *testing.T) {
	if os.Getenv("REPO_CONTEXT_CHILD") != "1" {
		t.Skip("subprocess only")
	}
	action := os.Getenv("REPO_CONTEXT_TEST_ACTION")
	if action == "" {
		action = "serve"
	}
	os.Args = []string{"repo-context", action}
	main()
	os.Exit(0)
}

func TestMCP(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := stdioCommand(ctx, t)
	cmd.Env = append(os.Environ(), "REPO_CONTEXT_CHILD=1", "REPO_CONTEXT_REPO=testdata/mixed")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	rd := bufio.NewScanner(out)
	id := 0
	type obj = map[string]any
	request := func(method string, params obj) obj {
		t.Helper()
		msg := obj{"jsonrpc": "2.0", "method": method, "params": params}
		notification := strings.HasPrefix(method, "notifications/")
		if !notification {
			id++
			msg["id"] = id
		}
		line, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("client %s", line)
		if _, err = fmt.Fprintln(in, string(line)); err != nil {
			t.Fatal(err)
		}
		if notification {
			return nil
		}
		if !rd.Scan() {
			t.Fatalf("missing %s response: %v", method, rd.Err())
		}
		t.Logf("server %s", rd.Text())
		var resp obj
		if err = json.Unmarshal(rd.Bytes(), &resp); err != nil || resp["jsonrpc"] != "2.0" || resp["id"] != float64(id) {
			t.Fatal("invalid envelope")
		}
		return resp
	}
	version := "2025-11-25"
	init := request("initialize", obj{"protocolVersion": version, "capabilities": obj{}, "clientInfo": obj{"name": "example-agent", "version": "1.0"}})["result"].(obj)
	if init["protocolVersion"] != version || init["capabilities"].(obj)["tools"] == nil {
		t.Fatal("negotiation")
	}
	request("notifications/initialized", obj{})
	tools := request("tools/list", obj{})["result"].(obj)["tools"].([]any)
	names := []string{}
	for _, entry := range tools {
		tool := entry.(obj)
		names = append(names, tool["name"].(string))
		if tool["inputSchema"].(obj)["type"] != "object" {
			t.Fatal("schema")
		}
	}
	cases := []struct {
		name     string
		args     obj
		fragment string
	}{
		{"get_repo_overview", obj{}, `"docs":["README.md"]`},
		{"list_services", obj{}, `"path":"api"`},
		{"get_commands", obj{"path": "api/main.go"}, `"go test -race ./..."`},
		{"get_owners", obj{"path": "api/main.go"}, `"owners":["@backend"]`},
		{"find_related_tests", obj{"file": "api/main.go"}, `"tests":["api/main_test.go"]`},
		{"get_danger_zones", obj{}, `"sensitive":[".env.example"]`},
	}
	if len(names) != len(cases) {
		t.Fatal(names)
	}
	call := func(name string, args obj) obj { return request("tools/call", obj{"name": name, "arguments": args}) }
	for _, c := range cases {
		if !slices.Contains(names, c.name) {
			t.Fatal(c.name)
		}
		result := call(c.name, c.args)["result"].(obj)
		data, _ := json.Marshal(result["structuredContent"])
		var text any
		if result["isError"] == true || !bytes.Contains(data, []byte(c.fragment)) || json.Unmarshal([]byte(result["content"].([]any)[0].(obj)["text"].(string)), &text) != nil || !reflect.DeepEqual(text, result["structuredContent"]) {
			t.Fatal(c.name)
		}
	}
	for _, bad := range []obj{{"path": "../escape"}, {"path": "/etc/passwd"}, {"path": `..\x`}, {}} {
		resp := call("get_commands", bad)
		if resp["error"] == nil && resp["result"].(obj)["isError"] != true {
			t.Fatal("invalid path accepted")
		}
	}
	if call("unknown", obj{})["error"] == nil {
		t.Fatal("unknown tool accepted")
	}
	if e = in.Close(); e != nil {
		t.Fatal(e)
	}
	if e = cmd.Wait(); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(stderr.String(), "CANARY_DO_NOT_EXPOSE") {
		t.Fatal("sensitive log")
	}
}

func TestCurrentClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := stdioCommand(ctx, t)
	cmd.Env = append(os.Environ(), "REPO_CONTEXT_CHILD=1", "REPO_CONTEXT_REPO=testdata/go")
	c := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "1"}, nil)
	session, e := c.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	}()
	v := session.InitializeResult().ProtocolVersion
	t.Logf("protocol=%s", v)
	if v != "2026-07-28" {
		t.Fatal(v)
	}
	list, e := session.ListTools(ctx, nil)
	if e != nil || len(list.Tools) != 6 {
		t.Fatal(e)
	}
	res, e := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_owners", Arguments: map[string]string{"path": "internal/cart/cart.go"}})
	if e != nil || res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "@team/cart") {
		t.Fatal(e)
	}
}

func TestLogRedaction(t *testing.T) {
	dir := t.TempDir()
	marker := "CANARY_DO_NOT_EXPOSE"
	put(t, dir, "package.json", "{"+marker)
	put(t, dir, ".env", "VALUE="+marker)
	for _, action := range []string{"scan", "check"} {
		cmd := stdioCommand(t.Context(), t)
		cmd.Env = append(os.Environ(), "REPO_CONTEXT_CHILD=1", "REPO_CONTEXT_REPO="+dir, "REPO_CONTEXT_TEST_ACTION="+action)
		data, err := cmd.CombinedOutput()
		if bytes.Contains(data, []byte(marker)) {
			t.Fatal("sensitive input in output")
		}
		if action == "scan" && (err != nil || !bytes.Contains(data, []byte("package.json: unreadable"))) {
			t.Fatal("expected parse warning", err)
		}
		if action == "check" && (err == nil || !bytes.Contains(data, []byte("missing or unsafe CONTEXT.md"))) {
			t.Fatal("expected logged error", err)
		}
	}
}
