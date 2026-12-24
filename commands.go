package main

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type Commands struct {
	Build  []string `json:"build"`
	Test   []string `json:"test"`
	Lint   []string `json:"lint"`
	Single []string `json:"single_test"`
}

func (r *Report) module(dir string) *Commands {
	if r.Modules[dir] == nil {
		r.Modules[dir] = &Commands{[]string{}, []string{}, []string{}, []string{}}
	}
	return r.Modules[dir]
}

func (m *Commands) add(target, cmd string) {
	switch strings.Split(strings.ReplaceAll(target, ":", "-"), "-")[0] {
	case "build", "compile":
		m.Build = append(m.Build, cmd)
	case "test", "e2e", "check":
		m.Test = append(m.Test, cmd)
	case "lint", "vet":
		m.Lint = append(m.Lint, cmd)
	}
}

func (r *Report) detect(n string, data []byte) {
	dir, b := path.Dir(n), path.Base(n)
	switch b {
	case "Dockerfile":
		r.service(dir, "Dockerfile")
	case "go.mod":
		if !regexp.MustCompile(`(?m)^module\s+[^\s]+`).Match(data) {
			r.warn(n)
			return
		}
		m := r.module(dir)
		m.add("build", "go build ./...")
		m.add("test", "go test ./...")
		m.add("lint", "go vet ./...")
		m.Single = append(m.Single, "go test ./path/to/package -run '^TestName$'")
		for _, lib := range []string{"testify", "gin-gonic/gin", "labstack/echo", "go-chi/chi", "ginkgo"} {
			if strings.Contains(string(data), "/"+lib) {
				r.Frameworks = append(r.Frameworks, lib)
			}
		}
	case "package.json":
		var pkg struct {
			Name                          string
			Scripts                       map[string]string
			Dependencies, DevDependencies map[string]string
		}
		if json.Unmarshal(data, &pkg) != nil || !strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
			r.warn(n)
			return
		}
		r.service(dir, "package.json")
		if regexp.MustCompile(`^[@a-zA-Z0-9./_-]+$`).MatchString(pkg.Name) {
			r.Packages[dir] = pkg.Name
		}
		m := r.module(dir)
		for _, lib := range []string{"jest", "mocha", "vitest", "express", "react", "vue", "next", "svelte", "@angular/core", "@playwright/test"} {
			if pkg.Dependencies[lib] != "" || pkg.DevDependencies[lib] != "" || strings.HasPrefix(pkg.Scripts["test"], lib+" ") || pkg.Scripts["test"] == lib {
				r.Frameworks = append(r.Frameworks, lib)
			}
		}
		script := regexp.MustCompile(`^[a-z]+([:-](unit|ci|integration|watch|prod|dev|app|all|e2e|fix))*$`)
		for k := range pkg.Scripts {
			if !script.MatchString(k) {
				continue
			}
			cmd := "npm run " + k
			if k == "test" {
				cmd = "npm test"
				m.Single = append(m.Single, "npm test -- path/to/test")
			}
			m.add(k, cmd)
		}
	case "Makefile", "GNUmakefile", "makefile":
		targets := regexp.MustCompile(`(?m)^([a-zA-Z0-9_-]+(?: +[a-zA-Z0-9_-]+)*) *:[^=]`)
		matches := targets.FindAllStringSubmatch(string(data)+"\n", -1)
		if len(matches) == 0 && strings.TrimSpace(string(data)) != "" && !strings.ContainsAny(string(data), "=:#") {
			r.warn(n)
		}
		for _, group := range matches {
			for _, k := range strings.Fields(group[1]) {
				if !sensitive(k) {
					r.module(dir).add(k, "make "+k)
				}
			}
		}
	case "pytest.ini", "conftest.py":
		r.Frameworks = append(r.Frameworks, "pytest")
	default:
		switch {
		case strings.HasSuffix(n, ".go"):
			r.goFile(n, data)
		case strings.HasPrefix(n, ".github/workflows/") && (path.Ext(n) == ".yaml" || path.Ext(n) == ".yml"):
			r.workflow(n, data)
		case strings.HasSuffix(n, ".py"):
			for _, lib := range []string{"pytest", "unittest", "django", "flask", "fastapi"} {
				if strings.Contains(string(data), "import "+lib) || strings.Contains(string(data), "from "+lib+" ") {
					r.Frameworks = append(r.Frameworks, lib)
				}
			}
		}
	}
}

func (r *Report) workflow(n string, data []byte) {
	type run struct {
		Dir string `yaml:"working-directory"`
	}
	type defaults struct{ Run run }
	var wf struct {
		Defaults defaults
		Jobs     map[string]struct {
			Defaults defaults
			Steps    []struct {
				Run string
				Dir string `yaml:"working-directory"`
			}
		}
	}
	if yaml.Unmarshal(data, &wf) != nil || wf.Jobs == nil {
		r.warn(n)
		return
	}
	// Only expose familiar command forms. Never copy inline credentials or shell expressions.
	allowed := regexp.MustCompile(`^(go (test|build|vet)( -race| -v| -cover| \.(/\.\.\.)?)*|golangci-lint run( \./\.\.\.)?|((npm|pnpm|yarn)( run)?|make) (test|lint|build|vet)(:ci)?|pytest|cargo (test|build|clippy))$`)
	for _, job := range wf.Jobs {
		for _, s := range job.Steps {
			dir := s.Dir
			if dir == "" {
				dir = job.Defaults.Run.Dir
			}
			if dir == "" {
				dir = wf.Defaults.Run.Dir
			}
			dir = strings.TrimPrefix(dir, "./")
			if dir == "" {
				dir = "."
			}
			if !valid(dir) || sensitive(dir) {
				continue
			}
			for _, line := range strings.Split(s.Run, "\n") {
				cmd := strings.TrimSpace(line)
				if !allowed.MatchString(cmd) {
					continue
				}
				kind := "lint"
				if strings.Contains(cmd, "test") {
					kind = "test"
				} else if strings.Contains(cmd, "build") {
					kind = "build"
				}
				r.module(dir).add(kind, cmd)
			}
		}
	}
}

type Discovery struct {
	Root     string    `json:"root"`
	Commands *Commands `json:"commands"`
}

func (r *Report) commands(n string) Discovery {
	for {
		if m := r.Modules[n]; m != nil {
			return Discovery{n, m}
		}
		if n == "." {
			break
		}
		n = path.Dir(n)
	}
	return Discovery{"", &Commands{[]string{}, []string{}, []string{}, []string{}}}
}
