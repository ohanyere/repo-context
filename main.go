// Command repo-context scans a repository and serves read-only context over MCP.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- run(ctx, os.Args[1:]) }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		select {
		case err = <-done:
		case <-time.After(5 * time.Second):
			err = errors.New("shutdown timeout")
		}
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("request failed", "component", "repo-context", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) (result error) {
	if len(args) == 0 {
		return errors.New("usage: repo-context scan|check|serve")
	}
	repo := os.Getenv("REPO_CONTEXT_REPO")
	if repo == "" {
		repo = "."
	}
	var js, md string
	switch args[0] {
	case "scan":
		flags := flag.NewFlagSet("scan", flag.ContinueOnError)
		flags.StringVar(&repo, "repo", repo, "repository root")
		flags.StringVar(&js, "json", "", "repository-relative JSON destination")
		flags.StringVar(&md, "md", "", "repository-relative Markdown destination")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("unexpected arguments")
		}
	case "serve", "check":
		if len(args) != 1 {
			return errors.New("unexpected arguments")
		}
	default:
		return errors.New("expected scan, check or serve")
	}
	abs, e := filepath.Abs(repo)
	if e != nil || repo == "" {
		return errors.New("invalid repository")
	}
	root, e := os.OpenRoot(abs)
	if e != nil {
		return fmt.Errorf("open repository: %w", e)
	}
	defer func() {
		if err := root.Close(); err != nil {
			result = errors.Join(result, fmt.Errorf("close repository: %w", err))
		}
	}()
	// Track a companion report so check can exclude it and verify its contents.
	var existing []byte
	if args[0] == "check" {
		st, err := root.Lstat("CONTEXT.md")
		if err != nil || !st.Mode().IsRegular() {
			return errors.New("missing or unsafe CONTEXT.md")
		}
		existing, err = root.ReadFile("CONTEXT.md")
		if err != nil {
			return fmt.Errorf("read CONTEXT.md: %w", err)
		}
		if _, suffix, ok := strings.Cut(string(existing), "\n<!-- companion "); ok {
			raw, err := hex.DecodeString(strings.TrimSuffix(suffix, " -->\n"))
			if err != nil {
				return errors.New("invalid companion path")
			}
			js = string(raw)
		}
	}
	skip := map[string]bool{}
	for _, dest := range []*string{&js, &md} {
		if *dest == "" {
			continue
		}
		if filepath.IsAbs(*dest) {
			*dest, e = filepath.Rel(abs, *dest)
			if e != nil {
				return e
			}
		}
		n := *dest
		if n == "." || !valid(n) || skip[n] || strings.Contains("/"+n+"/", "/.git/") || sensitive(n) {
			return errors.New("invalid or duplicate output path")
		}
		for parent := path.Dir(n); parent != "."; parent = path.Dir(parent) {
			info, err := root.Lstat(parent)
			if err != nil || !info.IsDir() {
				return errors.New("unsafe output directory")
			}
		}
		if info, err := root.Lstat(n); err == nil && !info.Mode().IsRegular() {
			return errors.New("unsafe output file")
		}
		skip[n] = true
	}
	r, e := scan(ctx, root, skip)
	if e != nil {
		return e
	}
	markdown := func() []byte {
		data := r.render(true)
		if js != "" {
			data = fmt.Appendf(data, "\n<!-- companion %x -->\n", js)
		}
		return data
	}
	switch args[0] {
	case "serve":
		return serve(ctx, r)
	case "check":
		if js != "" {
			data, err := root.ReadFile(js)
			if err != nil || !bytes.Equal(data, r.render(false)) {
				return errors.New("stale companion JSON")
			}
		}
		if !bytes.Equal(existing, markdown()) {
			return errors.New("stale CONTEXT.md: regenerate with scan --md CONTEXT.md")
		}
		return nil
	}
	if js == "" && md == "" {
		_, e = os.Stdout.Write(r.render(false))
		return e
	}
	for _, out := range []struct {
		name     string
		markdown bool
	}{{js, false}, {md, true}} {
		if out.name == "" {
			continue
		}
		tmp := out.name + ".repo-context.tmp"
		f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		var data []byte
		if out.markdown {
			data = markdown()
		} else {
			data = r.render(false)
		}
		_, err = f.Write(data)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = root.Rename(tmp, out.name)
		}
		if err != nil {
			_ = root.Remove(tmp)
			return fmt.Errorf("write report: %w", err)
		}
	}
	return nil
}
