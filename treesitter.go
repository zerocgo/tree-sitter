package treesitter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"structs"
	"sync"
	"unsafe"
)

// Point is a 0-based (Row, Column) byte position in a source document.
type Point struct {
	_      structs.HostLayout
	Row    uint32
	Column uint32
}

// Range is a byte and row/column span in a source document.
type Range struct {
	_          structs.HostLayout
	StartPoint Point
	EndPoint   Point
	StartByte  uint32
	EndByte    uint32
}

// InputEdit describes an incremental text edit applied to a Tree before re-parsing.
type InputEdit struct {
	_           structs.HostLayout
	StartByte   uint32
	OldEndByte  uint32
	NewEndByte  uint32
	StartPoint  Point
	OldEndPoint Point
	NewEndPoint Point
}

// Language represents a loaded Tree-sitter grammar.
type Language struct {
	core *coreRuntime
	raw  uintptr
}

var (
	langCacheMu       sync.Mutex
	langCache         = make(map[string]*Language)
	grammarSearchMu   sync.Mutex
	grammarSearchDirs []string
)

// DefaultGrammarDirEnvVar is consulted when resolving grammar shared libraries
// on disk (for example during local development or with -tags treesitter_noembed).
const DefaultGrammarDirEnvVar = "ZEROCGO_TREESITTER_GRAMMAR_DIR"

// SetGrammarSearchDirs appends directories searched by LoadBundledLanguage
// before falling back to embedded grammar bytes.
func SetGrammarSearchDirs(dirs ...string) {
	grammarSearchMu.Lock()
	grammarSearchDirs = append(grammarSearchDirs, dirs...)
	grammarSearchMu.Unlock()
}

// LoadBundledLanguage loads a grammar by symbol (e.g. "tree_sitter_go"),
// checking ZEROCGO_TREESITTER_GRAMMAR_DIR, configured search directories, the
// executable directory, and finally embedded raw or gzip-compressed bytes.
func LoadBundledLanguage(symbol string, embedded []byte) (*Language, error) {
	filename := grammarLibFilename(symbol)
	if dir := os.Getenv(DefaultGrammarDirEnvVar); dir != "" {
		cand := filepath.Join(dir, filename)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return LoadLanguageFile(cand, symbol)
		}
	}

	grammarSearchMu.Lock()
	dirs := append([]string(nil), grammarSearchDirs...)
	grammarSearchMu.Unlock()
	for _, dir := range dirs {
		cand := filepath.Join(dir, filename)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return LoadLanguageFile(cand, symbol)
		}
	}

	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		for _, cand := range []string{
			filepath.Join(exeDir, filename),
			filepath.Join(exeDir, "..", "Frameworks", filename),
		} {
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return LoadLanguageFile(cand, symbol)
			}
		}
	}

	if len(embedded) > 0 {
		return LoadLanguage(embedded, symbol)
	}
	return nil, fmt.Errorf(
		"treesitter: grammar %q (%s) not embedded and not found (set %s or build from a release tag)",
		symbol, filename, DefaultGrammarDirEnvVar,
	)
}

func grammarLibFilename(symbol string) string {
	switch runtime.GOOS {
	case "darwin":
		return symbol + ".dylib"
	case "windows":
		return symbol + ".dll"
	default:
		return symbol + ".so"
	}
}

// LoadLanguage loads a compiled Tree-sitter grammar from raw or gzip-compressed
// shared library bytes by invoking symbol (e.g. "tree_sitter_go").
func LoadLanguage(data []byte, symbol string) (*Language, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("treesitter: empty grammar library bytes for %q", symbol)
	}
	core, err := loadCore()
	if err != nil {
		return nil, err
	}
	path, err := extractEmbeddedLib(data, core.cacheDir)
	if err != nil {
		return nil, err
	}
	return LoadLanguageFile(path, symbol)
}

// LoadLanguageFile loads a compiled Tree-sitter grammar shared library from disk
// (compatible with standard tree-sitter / Neovim / Helix parser libraries).
func LoadLanguageFile(path, symbol string) (*Language, error) {
	core, err := loadCore()
	if err != nil {
		return nil, err
	}
	cacheKey := path + "\x00" + symbol
	langCacheMu.Lock()
	if cached, ok := langCache[cacheKey]; ok {
		langCacheMu.Unlock()
		return cached, nil
	}
	langCacheMu.Unlock()

	h, err := openOrReuseSharedLib(path)
	if err != nil {
		return nil, fmt.Errorf("treesitter: open grammar %q: %w", path, err)
	}
	fn, err := lookupSymbol(h, symbol)
	if err != nil {
		return nil, fmt.Errorf("treesitter: lookup grammar symbol %q in %q: %w", symbol, path, err)
	}
	langPtr := callGrammarEntry(fn)
	if langPtr == 0 {
		return nil, fmt.Errorf("treesitter: %s() returned NULL", symbol)
	}
	abiVer := callLangABIVersion(core.symLangABIVersion, langPtr)
	if abiVer < minCompatibleABIVers || abiVer > supportedABIVersion {
		return nil, fmt.Errorf(
			"treesitter: incompatible grammar ABI version %d for %s (supported %d..%d)",
			abiVer, symbol, minCompatibleABIVers, supportedABIVersion,
		)
	}

	lang := &Language{core: core, raw: langPtr}
	langCacheMu.Lock()
	langCache[cacheKey] = lang
	langCacheMu.Unlock()
	return lang, nil
}

// ABIVersion returns the language's Tree-sitter ABI version.
func (l *Language) ABIVersion() uint32 {
	if l == nil || l.raw == 0 {
		return 0
	}
	return callLangABIVersion(l.core.symLangABIVersion, l.raw)
}

// SymbolCount returns the number of distinct node types in the language.
func (l *Language) SymbolCount() uint32 {
	if l == nil || l.raw == 0 {
		return 0
	}
	return callLangSymbolCount(l.core.symLangSymbolCount, l.raw)
}

// SymbolName returns the name of the node kind for symbol.
func (l *Language) SymbolName(symbol uint16) string {
	if l == nil || l.raw == 0 {
		return ""
	}
	return cString(callLangSymbolName(l.core.symLangSymbolName, l.raw, symbol))
}

// FieldCount returns the number of distinct field names in the language.
func (l *Language) FieldCount() uint32 {
	if l == nil || l.raw == 0 {
		return 0
	}
	return callLangFieldCount(l.core.symLangFieldCount, l.raw)
}

// FieldName returns the field name for the given 1-based field ID.
func (l *Language) FieldName(id uint16) string {
	if l == nil || l.raw == 0 {
		return ""
	}
	return cString(callLangFieldName(l.core.symLangFieldName, l.raw, id))
}

// Parser parses source code into syntax Trees. A Parser is not safe for
// concurrent use from multiple goroutines.
type Parser struct {
	core *coreRuntime
	raw  uintptr
}

// NewParser allocates a new Tree-sitter Parser. Call Close when finished.
func NewParser() *Parser {
	core := mustCore()
	raw := callParserNew(core.symParserNew)
	p := &Parser{core: core, raw: raw}
	runtime.SetFinalizer(p, (*Parser).Close)
	return p
}

// Close releases the underlying native TSParser.
func (p *Parser) Close() {
	if p == nil || p.raw == 0 {
		return
	}
	raw := p.raw
	p.raw = 0
	runtime.SetFinalizer(p, nil)
	callParserDelete(p.core.symParserDelete, raw)
}

// SetLanguage configures the grammar used by the parser.
func (p *Parser) SetLanguage(lang *Language) error {
	if p == nil || p.raw == 0 {
		return errors.New("treesitter: parser is closed")
	}
	var langPtr uintptr
	if lang != nil {
		langPtr = lang.raw
	}
	if !callParserSetLanguage(p.core.symParserSetLanguage, p.raw, langPtr) {
		return errors.New("treesitter: failed to set parser language (ABI mismatch)")
	}
	return nil
}

// Reset instructs the parser to start the next parse from the beginning.
func (p *Parser) Reset() {
	if p == nil || p.raw == 0 {
		return
	}
	callParserReset(p.core.symParserReset, p.raw)
}

var emptyByte byte

// Parse parses src into a new syntax Tree. Pass oldTree (after calling
// oldTree.Edit) for incremental re-parsing, or nil for a full parse.
func (p *Parser) Parse(src []byte, oldTree *Tree) *Tree {
	if p == nil || p.raw == 0 {
		return nil
	}
	var oldRaw uintptr
	if oldTree != nil {
		oldRaw = oldTree.raw
	}
	srcPtr := &emptyByte
	if len(src) > 0 {
		srcPtr = unsafe.SliceData(src)
	}
	treeRaw := callParserParseString(p.core.symParserParseString, p.raw, oldRaw, srcPtr, uint32(len(src)))
	runtime.KeepAlive(src)
	runtime.KeepAlive(oldTree)
	if treeRaw == 0 {
		return nil
	}
	t := &Tree{core: p.core, raw: treeRaw}
	runtime.SetFinalizer(t, (*Tree).Close)
	return t
}

// Tree is an immutable syntax tree representing a parsed source document.
// Keep the Tree alive while inspecting any Node obtained from it.
type Tree struct {
	core *coreRuntime
	raw  uintptr
}

// Close releases the underlying native TSTree.
func (t *Tree) Close() {
	if t == nil || t.raw == 0 {
		return
	}
	raw := t.raw
	t.raw = 0
	runtime.SetFinalizer(t, nil)
	callTreeDelete(t.core.symTreeDelete, raw)
}

// Copy returns an inexpensive shallow clone of the tree (sharing immutable
// subtrees internally via reference counting).
func (t *Tree) Copy() *Tree {
	if t == nil || t.raw == 0 {
		return nil
	}
	raw := callTreeCopy(t.core.symTreeCopy, t.raw)
	if raw == 0 {
		return nil
	}
	c := &Tree{core: t.core, raw: raw}
	runtime.SetFinalizer(c, (*Tree).Close)
	return c
}

// RootNode returns the root Node of the syntax tree.
func (t *Tree) RootNode() Node {
	if t == nil || t.raw == 0 {
		return Node{}
	}
	return Node{tree: t, raw: callTreeRootNode(t.core.symTreeRootNode, t.raw)}
}

// Edit updates byte offsets and points in the tree to describe an edit before
// passing the tree as oldTree to Parser.Parse.
func (t *Tree) Edit(edit InputEdit) {
	if t == nil || t.raw == 0 {
		return
	}
	callTreeEdit(t.core.symTreeEdit, t.raw, &edit)
}

// ChangedRanges returns the source ranges whose syntactic structure changed
// between t (the old edited tree) and other (the newly parsed tree).
func (t *Tree) ChangedRanges(other *Tree) []Range {
	if t == nil || t.raw == 0 || other == nil || other.raw == 0 {
		return nil
	}
	var count uint32
	ptr := callTreeChangedRanges(t.core.symTreeChangedRanges, t.raw, other.raw, &count)
	if ptr == 0 || count == 0 {
		if ptr != 0 {
			callFree(t.core.symFree, ptr)
		}
		return nil
	}
	out := make([]Range, count)
	copy(out, unsafe.Slice((*Range)(foreignPtr(ptr)), count))
	callFree(t.core.symFree, ptr)
	return out
}
