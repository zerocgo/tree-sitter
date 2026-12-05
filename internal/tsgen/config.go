package main

import (
	"encoding/json"
	"fmt"
	"go/token"
	"os"
	"strings"
)

const (
	defaultTreeSitterVersion = "v0.27.2"
	modulePath               = "github.com/zerocgo/tree-sitter"
	defaultHighlightsPath    = "queries/highlights.scm"
)

// Target describes a supported prebuilt desktop OS/architecture pair.
type Target struct {
	OS       string
	Arch     string
	Ext      string
	CoreFile string
}

var allTargets = []Target{
	{OS: "linux", Arch: "amd64", Ext: "so", CoreFile: "libzerocgo_treesitter.so"},
	{OS: "linux", Arch: "arm64", Ext: "so", CoreFile: "libzerocgo_treesitter.so"},
	{OS: "darwin", Arch: "amd64", Ext: "dylib", CoreFile: "libzerocgo_treesitter.dylib"},
	{OS: "darwin", Arch: "arm64", Ext: "dylib", CoreFile: "libzerocgo_treesitter.dylib"},
	{OS: "windows", Arch: "amd64", Ext: "dll", CoreFile: "zerocgo_treesitter.dll"},
	{OS: "windows", Arch: "arm64", Ext: "dll", CoreFile: "zerocgo_treesitter.dll"},
}

func lookupTarget(goos, goarch string) (Target, error) {
	for _, t := range allTargets {
		if t.OS == goos && t.Arch == goarch {
			return t, nil
		}
	}
	return Target{}, fmt.Errorf("unsupported target %s/%s", goos, goarch)
}

// Grammar represents one entry in grammars.json.
type Grammar struct {
	Pkg        string  `json:"pkg"`
	Name       string  `json:"name,omitempty"`
	Symbol     string  `json:"symbol,omitempty"`
	Repo       string  `json:"repo"`
	Ref        string  `json:"ref"`
	Subdir     string  `json:"subdir,omitempty"`
	Highlights *string `json:"highlights,omitempty"`
	Sample     string  `json:"sample"`
}

func (g Grammar) highlightsSpec() (path string, required bool) {
	if g.Highlights == nil {
		return defaultHighlightsPath, false
	}
	if *g.Highlights == "" {
		return "", false
	}
	return *g.Highlights, true
}

func loadGrammars(path string) ([]Grammar, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var grammars []Grammar
	if err := dec.Decode(&grammars); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if len(grammars) == 0 {
		return nil, fmt.Errorf("%s contains no grammars", path)
	}

	seenPkg := make(map[string]struct{}, len(grammars))
	seenSym := make(map[string]struct{}, len(grammars))
	for i := range grammars {
		g := &grammars[i]
		if !isValidPkgName(g.Pkg) {
			return nil, fmt.Errorf("grammar[%d]: invalid pkg %q", i, g.Pkg)
		}
		if i > 0 && grammars[i-1].Pkg >= g.Pkg {
			return nil, fmt.Errorf("grammars.json must be sorted by pkg: %q should come before %q", g.Pkg, grammars[i-1].Pkg)
		}
		if g.Name == "" {
			g.Name = g.Pkg
		}
		if g.Symbol == "" {
			g.Symbol = "tree_sitter_" + g.Name
		}
		if g.Subdir == "" {
			g.Subdir = "."
		}
		if !strings.Contains(g.Repo, "/") {
			return nil, fmt.Errorf("grammar %q: invalid repo %q (expected owner/repo)", g.Pkg, g.Repo)
		}
		if g.Ref == "" {
			return nil, fmt.Errorf("grammar %q: missing ref", g.Pkg)
		}
		if g.Sample == "" {
			return nil, fmt.Errorf("grammar %q: missing sample", g.Pkg)
		}
		if _, dup := seenPkg[g.Pkg]; dup {
			return nil, fmt.Errorf("duplicate pkg %q", g.Pkg)
		}
		if _, dup := seenSym[g.Symbol]; dup {
			return nil, fmt.Errorf("duplicate symbol %q", g.Symbol)
		}
		seenPkg[g.Pkg] = struct{}{}
		seenSym[g.Symbol] = struct{}{}
	}
	return grammars, nil
}

func isValidPkgName(pkg string) bool {
	if pkg == "" || !token.IsIdentifier(pkg) || token.IsKeyword(pkg) {
		return false
	}
	for _, r := range pkg {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func filterSelection(all []Grammar, only string, allowCore bool) (selected []Grammar, includeCore bool, err error) {
	if strings.TrimSpace(only) == "" {
		return all, true, nil
	}
	byPkg := make(map[string]Grammar, len(all))
	for _, g := range all {
		byPkg[g.Pkg] = g
	}
	seen := make(map[string]struct{})
	for raw := range strings.SplitSeq(only, ",") {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if name == "core" && allowCore {
			includeCore = true
			continue
		}
		g, ok := byPkg[name]
		if !ok {
			return nil, false, fmt.Errorf("unknown package %q in -only", name)
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		selected = append(selected, g)
	}
	return selected, includeCore, nil
}
