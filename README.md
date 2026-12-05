### tree-sitter

[![CI](https://github.com/zerocgo/tree-sitter/actions/workflows/ci.yml/badge.svg)](https://github.com/zerocgo/tree-sitter/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/zerocgo/tree-sitter.svg)](https://pkg.go.dev/github.com/zerocgo/tree-sitter)

Zero-`cgo` Go bindings for [`tree-sitter`](https://github.com/tree-sitter/tree-sitter) powered by [`c0`](https://github.com/ekesti/c0).

Incremental parsing, AST traversal, S-expression queries, and batch syntax highlighting with `CGO_ENABLED=0` across 64-bit `linux`, `darwin`, and `windows` (`amd64` and `arm64`).

#### Usage

```sh
go get github.com/zerocgo/tree-sitter
```

```go
import (
	"fmt"
	"log"

	"github.com/zerocgo/tree-sitter"
	"github.com/zerocgo/tree-sitter/lang/golang"
)

func main() {
	lang, err := golang.Language()
	if err != nil {
		log.Fatal(err)
	}

	parser := treesitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(lang); err != nil {
		log.Fatal(err)
	}

	src := []byte("package main\nfunc add(a, b int) int { return a + b }\n")
	tree := parser.Parse(src, nil)
	defer tree.Close()

	query, err := treesitter.NewQuery(lang, golang.HighlightsQuery)
	if err != nil {
		log.Fatal(err)
	}
	defer query.Close()

	for _, span := range query.Highlight(tree.RootNode(), src, 0, 0) {
		fmt.Printf("%-16s %q\n", query.CaptureName(span.CaptureID), src[span.StartByte:span.EndByte])
	}
}
```

#### Languages

39 built-in grammars under `lang/*`: `bash`, `c`, `cmake`, `cpp`, `csharp`, `css`, `diff`, `dockerfile`, `elixir`, `erlang`, `glsl`, `golang`, `haskell`, `hcl`, `html`, `java`, `javascript`, `json`, `kotlin`, `lua`, `make`, `markdown`, `markdown_inline`, `nix`, `ocaml`, `php`, `python`, `regex`, `ruby`, `rust`, `scala`, `scss`, `svelte`, `toml`, `tsx`, `typescript`, `xml`, `yaml`, `zig`.

Use `treesitter.LoadLanguageFile(path, "tree_sitter_<name>")` to load external grammars, or build with `-tags treesitter_noembed` to load libraries from `ZEROCGO_TREESITTER_LIB` and `ZEROCGO_TREESITTER_GRAMMAR_DIR`.

Need another language? Issues and PRs adding grammars to [`grammars.json`](grammars.json) are welcome.

#### Performance

Measured on `linux/amd64` (AMD Ryzen 7 PRO 8840HS, Go 1.27 `CGO_ENABLED=0`) against native C `tree-sitter v0.27.2` (`gcc -O3`):

| Benchmark | Native C | `zerocgo/tree-sitter` | Allocs |
| --- | ---: | ---: | ---: |
| Go full parse (1,960 lines / 44 KB) | 4.51 ms | 4.41 ms | 16 B / 1 |
| Go incremental edit (1,960 lines) | 79.0 µs | 75.6 µs | 32 B / 2 |
| Go highlight (`HighlightInto`) | 2.86 ms | 2.95 ms | 0 B / 0 |
| Rust highlight (`CapturesInto`) | 3.97 ms | 3.45 ms | 0 B / 0 |
| Full-tree cursor walk (17,429 nodes) | 0.74 ms | 1.78 ms | 48 B / 1 |

### License

[MIT](LICENSE). Made by [Ray](https://github.com/so1ve) & [Ekesti Labs](https://github.com/ekesti) with ♥️
