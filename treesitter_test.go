package treesitter_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zerocgo/tree-sitter"
	"github.com/zerocgo/tree-sitter/lang/golang"
)

func initTestLib(t testing.TB) {
	t.Helper()
	if err := treesitter.Init(); err != nil {
		if os.Getenv(treesitter.DefaultEnvVar) == "" {
			t.Skipf("native library unavailable (%s not set and no embedded library): %v", treesitter.DefaultEnvVar, err)
		}
		t.Fatalf("treesitter.Init: %v", err)
	}
}

func sharedLibExt() string {
	switch runtime.GOOS {
	case "darwin":
		return "dylib"
	case "windows":
		return "dll"
	default:
		return "so"
	}
}

func TestIncrementalEditAndCursorAndNodes(t *testing.T) {
	initTestLib(t)

	lang, err := golang.Language()
	if err != nil {
		t.Fatal(err)
	}
	parser := treesitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(lang); err != nil {
		t.Fatal(err)
	}

	src1 := []byte("package main\n\nfunc foo(x int) int {\n\treturn x + 1\n}\n")
	tree1 := parser.Parse(src1, nil)
	defer tree1.Close()

	root := tree1.RootNode()
	if root.Kind() != "source_file" {
		t.Fatalf("root.Kind() = %q", root.Kind())
	}

	// Find function_declaration via TreeCursor
	cur := root.Walk()
	defer cur.Close()
	var fnNode treesitter.Node
	if cur.GotoFirstChild() {
		for {
			n := cur.Node()
			if n.Kind() == "function_declaration" {
				fnNode = n
				break
			}
			if !cur.GotoNextSibling() {
				break
			}
		}
	}
	if fnNode.IsNull() {
		t.Fatal("function_declaration not found via cursor")
	}
	nameNode := fnNode.ChildByFieldName("name")
	if nameNode.Text(src1) != "foo" {
		t.Fatalf("function name = %q, want foo", nameNode.Text(src1))
	}
	if !strings.Contains(fnNode.SExpr(), "function_declaration") {
		t.Fatalf("unexpected SExpr: %s", fnNode.SExpr())
	}

	// Incremental edit: change `return x + 1` to `return x + 1 + 2` (changes AST structure).
	editPos := uint32(bytes.Index(src1, []byte("+ 1")) + 3)
	src2 := []byte("package main\n\nfunc foo(x int) int {\n\treturn x + 1 + 2\n}\n")
	tree1.Edit(treesitter.InputEdit{
		StartByte:   editPos,
		OldEndByte:  editPos,
		NewEndByte:  editPos + 4,
		StartPoint:  treesitter.Point{Row: 3, Column: 13},
		OldEndPoint: treesitter.Point{Row: 3, Column: 13},
		NewEndPoint: treesitter.Point{Row: 3, Column: 17},
	})
	tree2 := parser.Parse(src2, tree1)
	defer tree2.Close()

	if tree2.RootNode().HasError() {
		t.Fatalf("incremental parse has error: %s", tree2.RootNode().SExpr())
	}
	changed := tree1.ChangedRanges(tree2)
	if len(changed) == 0 {
		t.Fatal("expected non-empty ChangedRanges after structural edit")
	}
	desc := tree2.RootNode().NamedDescendantForByteRange(editPos+3, editPos+4)
	if desc.Text(src2) != "2" {
		t.Fatalf("inserted literal = %q, want 2", desc.Text(src2))
	}
}

func TestQueryPredicatesAndErrorsAndGzipLoad(t *testing.T) {
	initTestLib(t)

	// Test LoadLanguage with gzipped bytes
	grammarDir := os.Getenv(treesitter.DefaultGrammarDirEnvVar)
	if grammarDir != "" {
		raw, err := os.ReadFile(filepath.Join(grammarDir, "tree_sitter_json."+sharedLibExt()))
		if err != nil {
			t.Fatalf("read json grammar library: %v", err)
		}
		var gz bytes.Buffer
		gw := gzip.NewWriter(&gz)
		if _, err := gw.Write(raw); err != nil {
			t.Fatal(err)
		}
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
		lang, err := treesitter.LoadLanguage(gz.Bytes(), "tree_sitter_json")
		if err != nil {
			t.Fatalf("LoadLanguage(gzip): %v", err)
		}
		if lang.SymbolCount() == 0 {
			t.Fatal("expected non-zero symbol count from gzip-loaded grammar")
		}
	}

	lang, err := golang.Language()
	if err != nil {
		t.Fatal(err)
	}

	// Invalid query returns *QueryError
	_, err = treesitter.NewQuery(lang, "(nonexistent_node_kind) @x")
	var qErr *treesitter.QueryError
	if !errors.As(err, &qErr) {
		t.Fatalf("expected *QueryError, got %T %v", err, err)
	}

	// Predicate filtering (#match?)
	q, err := treesitter.NewQuery(lang, `((identifier) @const (#match? @const "^[A-Z][A-Z0-9_]*$"))`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	parser := treesitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(lang); err != nil {
		t.Fatal(err)
	}
	src := []byte("package p\nconst MAX_SIZE = 10\nvar lower = MAX_SIZE\n")
	tree := parser.Parse(src, nil)
	defer tree.Close()

	spans := q.Highlight(tree.RootNode(), src, 0, 0)
	if len(spans) != 2 {
		t.Fatalf("expected 2 MAX_SIZE matches after #match? filter, got %d", len(spans))
	}
	for _, sp := range spans {
		if got := string(src[sp.StartByte:sp.EndByte]); got != "MAX_SIZE" {
			t.Fatalf("unexpected match %q", got)
		}
	}
}

func BenchmarkParseAndHighlightGo(b *testing.B) {
	initTestLib(b)

	lang, err := golang.Language()
	if err != nil {
		b.Fatal(err)
	}
	parser := treesitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(lang); err != nil {
		b.Fatal(err)
	}
	q, err := treesitter.NewQuery(lang, golang.HighlightsQuery)
	if err != nil {
		b.Fatal(err)
	}
	defer q.Close()

	// ~500-line realistic Go file
	var sb strings.Builder
	sb.WriteString("package bench\n\n")
	for range 100 {
		sb.WriteString("func compute(a, b int) int {\n\tif a > b {\n\t\treturn a*2 + b\n\t}\n\treturn b - a\n}\n\n")
	}
	src := []byte(sb.String())

	b.Run("Parse500Lines", func(b *testing.B) {
		for b.Loop() {
			tree := parser.Parse(src, nil)
			tree.Close()
		}
	})

	tree := parser.Parse(src, nil)
	defer tree.Close()
	root := tree.RootNode()
	dst := make([]treesitter.CaptureSpan, 8192)

	b.Run("CapturesInto500Lines", func(b *testing.B) {
		for b.Loop() {
			n, _ := q.CapturesInto(root, 0, 0, dst)
			if n == 0 {
				b.Fatal("empty")
			}
		}
	})

	b.Run("HighlightInto500Lines", func(b *testing.B) {
		for b.Loop() {
			spans, _ := q.HighlightInto(root, src, 0, 0, dst)
			if len(spans) == 0 {
				b.Fatal("empty")
			}
		}
	})
}
