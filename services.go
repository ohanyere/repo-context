package main

import (
	"go/parser"
	"go/token"
	"path"
	"strings"
)

type Service struct {
	Path    string   `json:"path"`
	Markers []string `json:"markers"`
}

func (r *Report) service(dir, marker string) {
	for i, s := range r.Services {
		if s.Path == dir {
			r.Services[i].Markers = sorted(append(s.Markers, marker))
			return
		}
	}
	r.Services = append(r.Services, Service{dir, []string{marker}})
}
func (r *Report) goFile(n string, data []byte) {
	f, e := parser.ParseFile(token.NewFileSet(), n, data, parser.SkipObjectResolution)
	if e != nil {
		r.warn(n)
		return
	}
	dir := path.Dir(n)
	if strings.HasSuffix(n, "_test.go") {
		for _, imp := range f.Imports {
			if imp.Path.Value == `"testing"` {
				r.Frameworks = append(r.Frameworks, "testing")
			}
		}
		return
	}
	r.Packages[dir] = f.Name.Name
	if f.Name.Name == "main" {
		r.service(dir, "package main")
	}
}

func testName(n string) (string, bool) {
	stem := strings.TrimSuffix(path.Base(n), path.Ext(n))
	for _, suffix := range []string{"_test", ".test", ".spec", "Test", "_spec"} {
		if strings.HasSuffix(stem, suffix) {
			return strings.TrimSuffix(stem, suffix), true
		}
	}
	if strings.HasPrefix(stem, "test_") {
		return strings.TrimPrefix(stem, "test_"), true
	}
	return stem, strings.Contains("/"+n, "/__tests__/")
}
func (r *Report) related(n string) []string {
	out := []string{}
	base, _ := testName(n)
	root := r.commands(n).Root
	for _, file := range r.Files {
		name, ok := testName(file)
		if !ok || file == n || r.commands(file).Root != root {
			continue
		}
		if name == base || path.Dir(n) == path.Dir(file) {
			out = append(out, file)
		}
	}
	return out
}
