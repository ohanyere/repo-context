package main

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type pathInput struct {
	Path string `json:"path" jsonschema:"repository-relative path or . for the root"`
}
type fileInput struct {
	File string `json:"file" jsonschema:"repository-relative source file"`
}
type overview struct {
	Languages  map[string]int    `json:"languages"`
	Frameworks []string          `json:"frameworks"`
	Services   []Service         `json:"services"`
	Packages   map[string]string `json:"packages"`
	Docs       []string          `json:"docs"`
	Warnings   []string          `json:"warnings"`
}
type services struct {
	Services []Service `json:"services"`
}
type zones struct {
	Zones map[string][]string `json:"danger_zones"`
}
type tests struct {
	Tests []string `json:"tests"`
}

func tool[I, O any](s *mcp.Server, name, description string, fn func(I) O) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, O, error) {
		var zero O
		switch v := any(in).(type) {
		case pathInput:
			if !valid(v.Path) {
				return nil, zero, errors.New("expected relative repository path")
			}
		case fileInput:
			if !valid(v.File) || v.File == "." {
				return nil, zero, errors.New("expected relative file")
			}
		}
		if ctx.Err() != nil {
			return nil, zero, ctx.Err()
		}
		return nil, fn(in), nil
	})
}

func serve(ctx context.Context, r *Report) error {
	s := mcp.NewServer(&mcp.Implementation{Name: "repo-context", Version: "0.1.0"}, nil)
	tool(s, "get_repo_overview", "Discover languages, frameworks, packages, services and key documents", func(struct{}) overview {
		return overview{r.Languages, r.Frameworks, r.Services, r.Packages, r.Docs, r.Warnings}
	})
	tool(s, "get_commands", "Find nearest module commands, including a single-test template. Review before use.", func(in pathInput) Discovery { return r.commands(in.Path) })
	tool(s, "get_owners", "Resolve the last matching CODEOWNERS rule", func(in pathInput) Ownership { return r.owners(in.Path) })
	tool(s, "list_services", "List service roots and their markers", func(struct{}) services { return services{r.Services} })
	tool(s, "find_related_tests", "Find tests by filename and package proximity", func(in fileInput) tests { return tests{r.related(in.File)} })
	tool(s, "get_danger_zones", "Locate generated, vendored, migration and sensitive paths", func(struct{}) zones { return zones{r.Zones} })
	return s.Run(ctx, &mcp.StdioTransport{})
}
