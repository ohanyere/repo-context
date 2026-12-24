package main

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func readReport(t *testing.T, dir string) *Report {
	t.Helper()
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	r, e := scan(t.Context(), root, nil)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func put(t *testing.T, dir, n, data string) {
	t.Helper()
	dest := filepath.Join(dir, n)
	if e := os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(dest, []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
}

//go:embed testdata/*.golden.json
var golden embed.FS

func TestGolden(t *testing.T) {
	for _, name := range []string{"go", "node", "mixed"} {
		t.Run(name, func(t *testing.T) {
			dir := "testdata/" + name
			a, b := readReport(t, dir), readReport(t, dir)
			for _, md := range []bool{false, true} {
				if !bytes.Equal(a.render(md), b.render(md)) {
					t.Fatal("unstable output")
				}
			}
			want, e := golden.ReadFile(dir + ".golden.json")
			if e != nil {
				t.Fatal(e)
			}
			if !bytes.Equal(want, a.render(false)) {
				t.Errorf("report differs from %s.golden.json", dir)
			}
		})
	}
}
func TestOwners(t *testing.T) {
	r := Report{dirs: map[string]bool{"src": true}}
	r.parseOwners("CODEOWNERS", "* @default\n*.go @gopher\n/src/ @core @dev\n/src/*.go @direct\n**/docs/** @docs\nlogs/ @ops\n/src/free/\napp?.js @js\n")
	for _, c := range []struct{ file, want string }{
		{"main.go", "@gopher"}, {"src", "@core @dev"}, {"src/x.go", "@direct"}, {"src/sub/y.go", "@core @dev"}, {"src/docs/start", "@docs"}, {"docs/sub/index", "@docs"}, {"sub/logs/file", "@ops"}, {"sub/src/x.go", "@gopher"}, {"src/free/foo", ""}, {"app1.js", "@js"}, {"app11.js", "@default"},
	} {
		if got := strings.Join(r.owners(c.file).Owners, " "); got != c.want {
			t.Errorf("%s got %s", c.file, got)
		}
	}
	r.parseOwners(".github/CODEOWNERS", "* @github")
	r.parseOwners("docs/CODEOWNERS", "* @docs")
	if r.owners("x").Owners[0] != "@github" {
		t.Fatal("precedence")
	}
}
func TestDiscovery(t *testing.T) {
	r := readReport(t, "testdata/mixed")
	d := r.commands("api/main.go")
	if d.Root != "api" || !slices.Contains(d.Commands.Test, "go test -race ./...") || !slices.Contains(d.Commands.Lint, "golangci-lint run") || len(d.Commands.Single) != 1 {
		t.Fatal(d)
	}
	if r.commands("web/src/total.ts").Commands.Build[0] != "npm run build" {
		t.Fatal("node")
	}
	if !reflect.DeepEqual(r.Zones, map[string][]string{"sensitive": {".env.example"}, "generated": {"web/src/generated.ts"}, "migrations": {"api/migrations"}, "vendored": {"vendor"}}) {
		t.Fatal(r.Zones)
	}
	g := readReport(t, "testdata/go")
	if !slices.Contains(g.Modules["."].Test, "make test") || len(g.related("internal/cart/cart.go")) != 2 {
		t.Fatal("Make or package discovery")
	}
	node := readReport(t, "testdata/node")
	if len(node.related("src/total.ts")) != 1 || len(node.owners("file").Owners) != 0 || node.owners("file").Note == "" {
		t.Fatal("naming or missing owners")
	}
}
func TestFreshness(t *testing.T) {
	d := t.TempDir()
	t.Setenv("REPO_CONTEXT_REPO", d)
	check := func() error { return run(t.Context(), []string{"check"}) }
	if check() == nil {
		t.Fatal("missing context")
	}
	put(t, d, "x.go", "package x\nconst A = 1")
	for _, value := range []string{"2", "3"} {
		args := []string{"scan", "--md", "CONTEXT.md"}
		if value == "3" {
			args = append(args, "--json", "out.json")
		}
		if e := run(t.Context(), args); e != nil {
			t.Fatal(e)
		}
		if e := check(); e != nil {
			t.Fatal(e)
		}
		put(t, d, "x.go", "package x\nconst A = "+value)
		if check() == nil {
			t.Fatal("stale accepted")
		}
	}
}
func TestBoundary(t *testing.T) {
	d, out := t.TempDir(), t.TempDir()
	marker := "CANARY_DO_NOT_EXPOSE"
	put(t, out, "package.json", `{"name":"`+marker+`"}`)
	if e := os.Symlink(out, filepath.Join(d, "link")); e != nil {
		t.Fatal(e)
	}
	put(t, d, ".gitignore", "dist/\n*.tmp\n!keep.tmp\n/a*.log\n**/bin/*\n")
	put(t, d, "sub/.gitignore", "one.js\n")
	for _, n := range []string{"dist/n.js", "sub/one.js", "sub/bin/b.js", "sub/n.tmp", "a.log", "sub/a.log", "keep.tmp", "sub/keep.js"} {
		put(t, d, n, "")
	}
	put(t, d, "secrets/package.json", `{"name":"`+marker+`"}`)
	put(t, d, "package.json", `{"scripts":{"test":"touch PWNED","build":"`+marker+`"}}`)
	put(t, d, ".github/workflows/ci.yml", "jobs:\n  job:\n    steps:\n      - run: go test -password "+marker)
	put(t, d, "bad/package.json", "{"+marker)
	put(t, d, ".github/workflows/bad.yml", "[")
	put(t, d, "oops.go", "package ?")
	put(t, d, "broken/go.mod", "garbage")
	put(t, d, "Makefile", "test:\n\ttouch PWNED\n")
	r := readReport(t, d)
	if len(r.Warnings) != 5 {
		t.Fatal(r.Warnings)
	}
	for _, n := range []string{"sub/a.log", "keep.tmp", "sub/keep.js"} {
		if !slices.Contains(r.Files, n) {
			t.Error(n)
		}
	}
	for _, n := range []string{"dist/n.js", "sub/one.js", "sub/bin/b.js", "sub/n.tmp", "a.log", "link/package.json", "secrets/package.json"} {
		if slices.Contains(r.Files, n) {
			t.Error(n)
		}
	}
	for _, md := range []bool{false, true} {
		if bytes.Contains(r.render(md), []byte(marker)) {
			t.Fatal("disclosure")
		}
	}
	if _, err := os.Stat(filepath.Join(d, "PWNED")); !os.IsNotExist(err) {
		t.Fatal("command executed")
	}
	for _, dest := range []string{"../escape", "link/new", ".git/config", filepath.Join(out, "out")} {
		if run(t.Context(), []string{"scan", "--repo", d, "--json", dest}) == nil {
			t.Fatal("unsafe write")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if run(ctx, []string{"scan", "--repo", d}) == nil {
		t.Error("ignored cancellation")
	}
}
func TestScale(t *testing.T) {
	if os.Getenv("REPO_CONTEXT_SCALE") != "1" {
		t.Skip("make bench")
	}
	d := t.TempDir()
	for i := range 5000 {
		put(t, d, fmt.Sprintf("pkg%d/file%d.go", i%50, i), "package scale\nfunc Value() int {return 42}\n")
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	r := readReport(t, d)
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	t.Logf("files=%d scan=%s throughput=%.2f files/s", len(r.Files), elapsed, float64(len(r.Files))/elapsed.Seconds())
	t.Logf("allocated_bytes=%d allocations=%d heap_before_bytes=%d heap_after_bytes=%d", after.TotalAlloc-before.TotalAlloc, after.Mallocs-before.Mallocs, before.HeapAlloc, after.HeapAlloc)
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		for line := range strings.SplitSeq(string(status), "\n") {
			if strings.HasPrefix(line, "VmHWM:") {
				t.Log("test process peak RSS", line)
			}
		}
	}
	if len(r.Files) != 5000 || elapsed >= 5*time.Second {
		t.Fail()
	}
}
