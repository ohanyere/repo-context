package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Report struct {
	Languages  map[string]int       `json:"languages"`
	Frameworks []string             `json:"frameworks"`
	Lint       []string             `json:"lint_configs"`
	Style      string               `json:"commit_style"`
	Docs       []string             `json:"docs"`
	Services   []Service            `json:"services"`
	Packages   map[string]string    `json:"packages"`
	Modules    map[string]*Commands `json:"commands"`
	OwnerFile  string               `json:"owner_file"`
	Rules      []Rule               `json:"ownership"`
	Zones      map[string][]string  `json:"danger_zones"`
	Files      []string             `json:"files"`
	Warnings   []string             `json:"warnings"`
	Digest     string               `json:"sha256"`
	patterns   []pattern
	dirs       map[string]bool
}

func (r *Report) warn(n string) {
	r.Warnings = append(r.Warnings, n+": unreadable or invalid input skipped")
}
func sorted(a []string) []string { slices.Sort(a); return slices.Compact(a) }
func valid(n string) bool {
	return fs.ValidPath(n) && !strings.ContainsAny(n, "\\:") && strings.IndexFunc(n, unicode.IsControl) < 0
}
func sensitive(b string) bool {
	b = strings.ToLower(b)
	for _, s := range []string{"secret", "credential", "password", "private_key", "id_rsa", "id_ed25519", ".env", ".aws", ".ssh", ".npmrc", ".netrc", ".kube", ".gnupg", ".dockercfg", ".azure", ".codex", ".agents", "token", "tfstate"} {
		if strings.Contains(b, s) {
			return true
		}
	}
	return b == ".docker" || b == "auth.json" || b == ".gitconfig" || slices.Contains([]string{".pem", ".key", ".p12", ".pfx", ".jks", ".envrc"}, path.Ext(b))
}

func scan(ctx context.Context, root *os.Root, skip map[string]bool) (*Report, error) {
	r := &Report{
		Languages:  map[string]int{},
		Frameworks: []string{}, Lint: []string{}, Docs: []string{},
		Services: []Service{}, Packages: map[string]string{},
		Modules: map[string]*Commands{}, Rules: []Rule{}, Zones: map[string][]string{},
		Files: []string{}, Warnings: []string{}, dirs: map[string]bool{}}
	langs := map[string]string{".go": "Go", ".js": "JavaScript", ".mjs": "JavaScript", ".jsx": "JavaScript", ".ts": "TypeScript", ".tsx": "TypeScript", ".py": "Python", ".rs": "Rust", ".java": "Java", ".rb": "Ruby", ".sh": "Shell", ".cs": "C#", ".cpp": "C++", ".c": "C", ".php": "PHP", ".kt": "Kotlin", ".swift": "Swift", ".sql": "SQL"}
	generated := regexp.MustCompile(`(?im)^\s*(?://|#|/[*]|[*]|<!--|--|;|DO NOT EDIT).*DO NOT EDIT|^DO NOT EDIT`)
	h := sha256.New()
	rules := map[string][]pattern{}
	tree := root.FS()
	err := fs.WalkDir(tree, ".", func(n string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if n == "." {
				return err
			}
			r.warn(n)
			return nil
		}
		b, dir := path.Base(n), path.Dir(n)
		omit := func() error {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if b == ".git" || skip[n] || n == "CONTEXT.md" || !valid(n) || d.Type()&fs.ModeSymlink != 0 {
			return omit()
		}
		list := rules[dir]
		ignored := false
		for _, p := range list {
			if p.matches(n, d.IsDir()) {
				ignored = !p.negate
			}
		}
		if ignored {
			return omit()
		}
		zone := func(k string) { r.Zones[k] = append(r.Zones[k], n) }
		if sensitive(b) {
			zone("sensitive")
			return omit()
		}
		if b == "vendor" || b == "node_modules" || b == "third_party" {
			zone("vendored")
			return omit()
		}
		if b == "migrations" || b == "migration" || strings.HasSuffix(b, ".up.sql") || strings.HasSuffix(b, ".down.sql") {
			zone("migrations")
		}
		if d.IsDir() {
			r.dirs[n] = true
			ig := path.Join(n, ".gitignore")
			if st, e := root.Lstat(ig); e == nil && st.Mode().IsRegular() {
				if st.Size() > 2<<20 {
					r.warn(ig)
					return fs.SkipDir
				}
				data, e := root.ReadFile(ig)
				if e != nil || !utf8.Valid(data) {
					r.warn(ig)
					return fs.SkipDir
				}
				list = r.ignoreRules(ig, string(data), slices.Clip(list))
			}
			rules[n] = list
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, e := root.Open(n)
		if e != nil {
			r.warn(n)
			return nil
		}
		sum := sha256.New()
		data, e := io.ReadAll(io.LimitReader(io.TeeReader(f, sum), 2<<20))
		var extra int64
		if e == nil && len(data) == 2<<20 {
			extra, e = io.Copy(sum, f)
		}
		if closeErr := f.Close(); e != nil || closeErr != nil {
			r.warn(n)
			return nil
		}
		if _, err := fmt.Fprintf(h, "%s\x00%x\n", n, sum.Sum(nil)); err != nil {
			return fmt.Errorf("fingerprint: %w", err)
		}
		r.Files = append(r.Files, n)
		if lang := langs[path.Ext(n)]; lang != "" {
			r.Languages[lang]++
		}
		if generated.Match(data[:min(len(data), 8192)]) {
			zone("generated")
		}
		if strings.HasSuffix(b, ".md") && (dir == "." || dir == "docs" || strings.HasPrefix(b, "README")) {
			r.Docs = append(r.Docs, n)
		}
		if strings.Contains(b, "eslint") || strings.HasPrefix(b, ".golangci.") || b == "ruff.toml" || b == ".flake8" || b == "biome.json" {
			r.Lint = append(r.Lint, n)
		}
		if extra > 0 || !utf8.Valid(data) {
			if langs[path.Ext(n)] != "" || b == "package.json" || b == "Makefile" || b == "go.mod" || b == "CODEOWNERS" || strings.HasPrefix(n, ".github/workflows/") {
				r.warn(n)
			}
			return nil
		}
		if b == "CODEOWNERS" {
			r.parseOwners(n, string(data))
		}
		r.detect(n, data)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk: %w", err)
	}
	r.Digest = fmt.Sprintf("%x", h.Sum(nil))
	r.Style = commitStyle(ctx, root)
	r.Frameworks = sorted(r.Frameworks)
	r.Warnings = sorted(r.Warnings)
	r.Files = sorted(r.Files)
	r.Docs = sorted(r.Docs)
	r.Lint = sorted(r.Lint)
	for k, a := range r.Zones {
		r.Zones[k] = sorted(a)
	}
	for _, m := range r.Modules {
		m.Build = sorted(m.Build)
		m.Test = sorted(m.Test)
		m.Lint = sorted(m.Lint)
		m.Single = sorted(m.Single)
	}
	slices.SortFunc(r.Services, func(a, b Service) int { return strings.Compare(a.Path, b.Path) })
	if r.OwnerFile == "" {
		r.Warnings = append(r.Warnings, "CODEOWNERS missing")
		r.Warnings = sorted(r.Warnings)
	}
	return r, ctx.Err()
}

// Refuse redirected Git metadata, hooks, external object stores and config includes.
func commitStyle(ctx context.Context, root *os.Root) string {
	const unknown = "unknown"
	st, e := root.Lstat(".git")
	if e != nil || !st.IsDir() {
		return unknown
	}
	for _, n := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates", "config.worktree"} {
		if _, e := root.Lstat(".git/" + n); !os.IsNotExist(e) {
			return unknown
		}
	}
	safe := true
	_ = fs.WalkDir(root.FS(), ".git", func(_ string, d fs.DirEntry, e error) error {
		if ctx.Err() != nil || e != nil || (!d.IsDir() && !d.Type().IsRegular()) {
			safe = false
			return fs.SkipAll
		}
		return nil
	})
	if !safe {
		return unknown
	}
	if st, e := root.Lstat(".git/config"); e != nil || st.Size() > 1<<20 {
		return unknown
	}
	cfg, e := root.ReadFile(".git/config")
	if e != nil || regexp.MustCompile(`(?im)include|\\|promisor|partialclone|fsmonitor|worktree|alternate`).Match(cfg) {
		return unknown
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-pager", "--git-dir=.git", "-c", "core.hooksPath=/dev/null", "log", "--no-show-signature", "--no-notes", "-20", "--format=%s")
	cmd.Dir = root.Name()
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1"}
	data, e := cmd.Output()
	if e != nil || len(data) == 0 {
		return unknown
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	conventional := regexp.MustCompile(`^[a-z]+(\([^)]+\))?!?: `)
	count := 0
	for _, line := range lines {
		if conventional.MatchString(line) {
			count++
		}
	}
	if count*2 > len(lines) {
		return "conventional"
	}
	return "free-form"
}
