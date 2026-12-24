package main

import (
	"errors"
	"path"
	"regexp"
	"strings"
)

type Rule struct {
	Pattern string   `json:"pattern"`
	Owners  []string `json:"owners"`
}

type pattern struct {
	base        string
	re          *regexp.Regexp
	dir, negate bool
}

// A slash in the middle anchors the glob at the rule file's directory.
func glob(base, s string) (pattern, error) {
	p := pattern{base: base, dir: strings.HasSuffix(s, "/")}
	if len(s) > 4096 {
		return p, errors.New("oversized pattern")
	}
	s = strings.TrimSuffix(s, "/")
	expr := "^"
	if !strings.Contains(s, "/") {
		expr += "(?:.*/)?"
	}
	s = strings.TrimPrefix(s, "/")
	for len(s) > 0 {
		switch {
		case strings.HasPrefix(s, "**/"):
			expr += "(?:.*/)?"
			s = s[3:]
		case strings.HasPrefix(s, "**"):
			expr += ".*"
			s = s[2:]
		case s[0] == '*':
			expr += "[^/]*"
			s = s[1:]
		case s[0] == '?':
			expr += "[^/]"
			s = s[1:]
		case s[0] == '[' && strings.Contains(s, "]"):
			i := strings.IndexByte(s, ']')
			expr += strings.Replace(s[:i+1], "[!", "[^", 1)
			s = s[i+1:]
		case s[0] == '\\' && len(s) > 1:
			expr += regexp.QuoteMeta(s[1:2])
			s = s[2:]
		default:
			i := 1
			for i < len(s) && !strings.ContainsRune("*?[\\", rune(s[i])) {
				i++
			}
			expr += regexp.QuoteMeta(s[:i])
			s = s[i:]
		}
	}
	var err error
	p.re, err = regexp.Compile(expr + "$")
	return p, err
}

func (p pattern) matches(name string, dir bool) bool {
	if p.base != "." {
		name = strings.TrimPrefix(name, p.base+"/")
	}
	return (!p.dir || dir) && p.re.MatchString(name)
}

func (r *Report) ignoreRules(name, stringData string, rules []pattern) []pattern {
	for _, s := range strings.Split(stringData, "\n") {
		s = strings.TrimRight(s, " \r")
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		p, err := glob(path.Dir(name), strings.TrimPrefix(s, "!"))
		if err != nil {
			r.warn(name)
			continue
		}
		p.negate = strings.HasPrefix(s, "!")
		rules = append(rules, p)
	}
	return rules
}

func (r *Report) parseOwners(name, data string) {
	rank := func(n string) int {
		switch n {
		case ".github/CODEOWNERS":
			return 3
		case "CODEOWNERS":
			return 2
		case "docs/CODEOWNERS":
			return 1
		}
		return 0
	}
	if rank(name) <= rank(r.OwnerFile) {
		return
	}
	r.OwnerFile = name
	r.Rules = []Rule{}
	r.patterns = nil
	identity := regexp.MustCompile(`^(@[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)?|[a-zA-Z0-9.+_-]+@[a-zA-Z0-9.-]+)$`)
	for _, line := range strings.Split(data, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(strings.ReplaceAll(line, `\ `, "\x00"))
		if len(f) == 0 {
			continue
		}
		s := strings.ReplaceAll(f[0], "\x00", " ")
		p, err := glob(".", s)
		valid := err == nil && !strings.HasPrefix(s, "!") && !strings.ContainsAny(s, "[]")
		for _, owner := range f[1:] {
			valid = valid && identity.MatchString(owner)
		}
		if !valid {
			r.warn(name)
			continue
		}
		r.Rules = append(r.Rules, Rule{s, f[1:]})
		r.patterns = append(r.patterns, p)
	}
}

type Ownership struct {
	Owners []string `json:"owners"`
	Note   string   `json:"note,omitempty"`
}

func (r *Report) owners(name string) Ownership {
	for i := len(r.patterns) - 1; i >= 0; i-- {
		for n := name; n != "."; n = path.Dir(n) {
			if r.patterns[i].matches(n, n != name || r.dirs[n]) {
				return Ownership{Owners: r.Rules[i].Owners}
			}
		}
	}
	note := "no matching rule"
	if r.OwnerFile == "" {
		note = "CODEOWNERS missing"
	}
	return Ownership{[]string{}, note}
}
