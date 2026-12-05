package treesitter

//go:generate go run github.com/ekesti/c0/cmd/c0 -targets linux/amd64,linux/arm64,darwin/amd64,darwin/arm64,windows/amd64,windows/arm64

import (
	"fmt"
	"structs"
	"unsafe"
)

const (
	supportedABIVersion  = 15
	minCompatibleABIVers = 13
)

type rawQueryCapture struct {
	_     structs.HostLayout
	node  rawNode
	index uint32
}

type rawQueryMatch struct {
	_            structs.HostLayout
	id           uint32
	patternIndex uint16
	captureCount uint16
	captures     uintptr
}

//c0:c noreenter
type tsAPI interface { //nolint:unused // c0 directive spec interface
	// Language
	callLangABIVersion(fn, lang uintptr) uint32
	callLangSymbolCount(fn, lang uintptr) uint32
	callLangSymbolName(fn, lang uintptr, sym uint16) uintptr
	callLangFieldCount(fn, lang uintptr) uint32
	callLangFieldName(fn, lang uintptr, id uint16) uintptr
	callGrammarEntry(fn uintptr) uintptr

	// Parser
	callParserNew(fn uintptr) uintptr
	callParserDelete(fn, parser uintptr)
	callParserSetLanguage(fn, parser, lang uintptr) bool
	callParserReset(fn, parser uintptr)
	callParserParseString(fn, parser, oldTree uintptr, src *byte, length uint32) uintptr

	// Tree
	callTreeDelete(fn, tree uintptr)
	callTreeCopy(fn, tree uintptr) uintptr
	callTreeRootNode(fn, tree uintptr) rawNode
	callTreeEdit(fn, tree uintptr, edit *InputEdit)
	callTreeChangedRanges(fn, oldTree, newTree uintptr, outLen *uint32) uintptr

	// Node (direct by-value TSNode / TSPoint via c0 ABI lowering)
	callNodeFlag(fn uintptr, n rawNode) bool
	callNodeSymbol(fn uintptr, n rawNode) uint16
	callNodeType(fn uintptr, n rawNode) uintptr
	callNodeU32(fn uintptr, n rawNode) uint32
	callNodePoint(fn uintptr, n rawNode) Point
	callNodeChild(fn uintptr, n rawNode, idx uint32) rawNode
	callNodeChildByField(fn uintptr, n rawNode, name *byte, nameLen uint32) rawNode
	callNodeNav(fn uintptr, n rawNode) rawNode
	callNodeDescRange(fn uintptr, n rawNode, start, end uint32) rawNode
	callNodeString(fn uintptr, n rawNode) uintptr
	callFree(fn, p uintptr)

	// TreeCursor (by-value TSTreeCursor on Go struct, zero malloc)
	callCursorNew(fn uintptr, n rawNode) rawTreeCursor
	callCursorDelete(fn uintptr, c *rawTreeCursor)
	callCursorReset(fn uintptr, c *rawTreeCursor, n rawNode)
	callCursorCurrentNode(fn uintptr, c *rawTreeCursor) rawNode
	callCursorCurrentFieldName(fn uintptr, c *rawTreeCursor) uintptr
	callCursorMove(fn uintptr, c *rawTreeCursor) bool
	callCursorChildForByte(fn uintptr, c *rawTreeCursor, byteOff uint32) int64

	// Query & QueryCursor
	callQueryNew(fn, lang uintptr, src *byte, length uint32, errOff, errType *uint32) uintptr
	callQueryDelete(fn, q uintptr)
	callQueryU32(fn, q uintptr) uint32
	callQueryNameForID(fn, q uintptr, id uint32, outLen *uint32) uintptr
	callQueryPredicates(fn, q uintptr, patIdx uint32, outLen *uint32) uintptr

	callQueryCursorNew(fn uintptr) uintptr
	callQueryCursorDelete(fn, cur uintptr)
	callQueryCursorSetByteRange(fn, cur uintptr, start, end uint32)
	callQueryCursorExec(fn, cur, q uintptr, n rawNode)
	callQueryCursorNextCapture(fn, cur uintptr, match *rawQueryMatch, capIdx *uint32) bool

	// Optional batch fast-path from native/shim.c
	callQueryCapturesInto(fn, q uintptr, n rawNode, start, end uint32, out *CaptureSpan, capLen uint32, total *uint32) uint32
}

func foreignPtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func cString(addr uintptr) string {
	if addr == 0 {
		return ""
	}
	p := (*byte)(foreignPtr(addr))
	var n int
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}

func foreignString(addr uintptr, n uint32) string {
	if addr == 0 || n == 0 {
		return ""
	}
	return string(unsafe.Slice((*byte)(foreignPtr(addr)), n))
}

type coreRuntime struct {
	handle   uintptr
	path     string
	cacheDir string

	// Language
	symLangABIVersion  uintptr
	symLangSymbolCount uintptr
	symLangSymbolName  uintptr
	symLangFieldCount  uintptr
	symLangFieldName   uintptr

	// Parser
	symParserNew         uintptr
	symParserDelete      uintptr
	symParserSetLanguage uintptr
	symParserReset       uintptr
	symParserParseString uintptr

	// Tree
	symTreeDelete        uintptr
	symTreeCopy          uintptr
	symTreeRootNode      uintptr
	symTreeEdit          uintptr
	symTreeChangedRanges uintptr

	// Node
	symNodeIsNamed        uintptr
	symNodeIsMissing      uintptr
	symNodeIsExtra        uintptr
	symNodeHasError       uintptr
	symNodeIsError        uintptr
	symNodeSymbol         uintptr
	symNodeType           uintptr
	symNodeStartByte      uintptr
	symNodeEndByte        uintptr
	symNodeStartPoint     uintptr
	symNodeEndPoint       uintptr
	symNodeChildCount     uintptr
	symNodeNamedChildCnt  uintptr
	symNodeChild          uintptr
	symNodeNamedChild     uintptr
	symNodeChildByField   uintptr
	symNodeParent         uintptr
	symNodeNextSibling    uintptr
	symNodePrevSibling    uintptr
	symNodeNextNamedSib   uintptr
	symNodePrevNamedSib   uintptr
	symNodeDescForRange   uintptr
	symNodeNamedDescRange uintptr
	symNodeString         uintptr
	symFree               uintptr

	// TreeCursor
	symCursorNew              uintptr
	symCursorDelete           uintptr
	symCursorReset            uintptr
	symCursorCurrentNode      uintptr
	symCursorCurrentFieldName uintptr
	symCursorGotoParent       uintptr
	symCursorGotoFirstChild   uintptr
	symCursorGotoNextSibling  uintptr
	symCursorGotoChildForByte uintptr

	// Query & QueryCursor
	symQueryNew                uintptr
	symQueryDelete             uintptr
	symQueryPatternCount       uintptr
	symQueryCaptureCount       uintptr
	symQueryCaptureName        uintptr
	symQueryStringCount        uintptr
	symQueryStringValue        uintptr
	symQueryPredicates         uintptr
	symQueryCursorNew          uintptr
	symQueryCursorDelete       uintptr
	symQueryCursorSetByteRange uintptr
	symQueryCursorExec         uintptr
	symQueryCursorNextCapture  uintptr

	// Optional batch fast-path (present in bundled zerocgo_treesitter, optional on stock libtree-sitter)
	symQueryCapturesInto uintptr
}

func bindCoreRuntime(handle uintptr, path, cacheDir string) (*coreRuntime, error) {
	c := &coreRuntime{handle: handle, path: path, cacheDir: cacheDir}
	req := func(name string, dst *uintptr) error {
		sym, err := lookupSymbol(handle, name)
		if err != nil {
			return fmt.Errorf("treesitter: lookup %s in %q: %w", name, path, err)
		}
		*dst = sym
		return nil
	}

	bindings := []struct {
		name string
		dst  *uintptr
	}{
		{"ts_language_abi_version", &c.symLangABIVersion},
		{"ts_language_symbol_count", &c.symLangSymbolCount},
		{"ts_language_symbol_name", &c.symLangSymbolName},
		{"ts_language_field_count", &c.symLangFieldCount},
		{"ts_language_field_name_for_id", &c.symLangFieldName},

		{"ts_parser_new", &c.symParserNew},
		{"ts_parser_delete", &c.symParserDelete},
		{"ts_parser_set_language", &c.symParserSetLanguage},
		{"ts_parser_reset", &c.symParserReset},
		{"ts_parser_parse_string", &c.symParserParseString},

		{"ts_tree_delete", &c.symTreeDelete},
		{"ts_tree_copy", &c.symTreeCopy},
		{"ts_tree_root_node", &c.symTreeRootNode},
		{"ts_tree_edit", &c.symTreeEdit},
		{"ts_tree_get_changed_ranges", &c.symTreeChangedRanges},

		{"ts_node_is_named", &c.symNodeIsNamed},
		{"ts_node_is_missing", &c.symNodeIsMissing},
		{"ts_node_is_extra", &c.symNodeIsExtra},
		{"ts_node_has_error", &c.symNodeHasError},
		{"ts_node_is_error", &c.symNodeIsError},
		{"ts_node_symbol", &c.symNodeSymbol},
		{"ts_node_type", &c.symNodeType},
		{"ts_node_start_byte", &c.symNodeStartByte},
		{"ts_node_end_byte", &c.symNodeEndByte},
		{"ts_node_start_point", &c.symNodeStartPoint},
		{"ts_node_end_point", &c.symNodeEndPoint},
		{"ts_node_child_count", &c.symNodeChildCount},
		{"ts_node_named_child_count", &c.symNodeNamedChildCnt},
		{"ts_node_child", &c.symNodeChild},
		{"ts_node_named_child", &c.symNodeNamedChild},
		{"ts_node_child_by_field_name", &c.symNodeChildByField},
		{"ts_node_parent", &c.symNodeParent},
		{"ts_node_next_sibling", &c.symNodeNextSibling},
		{"ts_node_prev_sibling", &c.symNodePrevSibling},
		{"ts_node_next_named_sibling", &c.symNodeNextNamedSib},
		{"ts_node_prev_named_sibling", &c.symNodePrevNamedSib},
		{"ts_node_descendant_for_byte_range", &c.symNodeDescForRange},
		{"ts_node_named_descendant_for_byte_range", &c.symNodeNamedDescRange},
		{"ts_node_string", &c.symNodeString},

		{"ts_tree_cursor_new", &c.symCursorNew},
		{"ts_tree_cursor_delete", &c.symCursorDelete},
		{"ts_tree_cursor_reset", &c.symCursorReset},
		{"ts_tree_cursor_current_node", &c.symCursorCurrentNode},
		{"ts_tree_cursor_current_field_name", &c.symCursorCurrentFieldName},
		{"ts_tree_cursor_goto_parent", &c.symCursorGotoParent},
		{"ts_tree_cursor_goto_first_child", &c.symCursorGotoFirstChild},
		{"ts_tree_cursor_goto_next_sibling", &c.symCursorGotoNextSibling},
		{"ts_tree_cursor_goto_first_child_for_byte", &c.symCursorGotoChildForByte},

		{"ts_query_new", &c.symQueryNew},
		{"ts_query_delete", &c.symQueryDelete},
		{"ts_query_pattern_count", &c.symQueryPatternCount},
		{"ts_query_capture_count", &c.symQueryCaptureCount},
		{"ts_query_capture_name_for_id", &c.symQueryCaptureName},
		{"ts_query_string_count", &c.symQueryStringCount},
		{"ts_query_string_value_for_id", &c.symQueryStringValue},
		{"ts_query_predicates_for_pattern", &c.symQueryPredicates},
		{"ts_query_cursor_new", &c.symQueryCursorNew},
		{"ts_query_cursor_delete", &c.symQueryCursorDelete},
		{"ts_query_cursor_set_byte_range", &c.symQueryCursorSetByteRange},
		{"ts_query_cursor_exec", &c.symQueryCursorExec},
		{"ts_query_cursor_next_capture", &c.symQueryCursorNextCapture},
	}

	for _, b := range bindings {
		if err := req(b.name, b.dst); err != nil {
			return nil, err
		}
	}

	// Prefer zts_free (cross-CRT safe on Windows), fall back to libc free on Unix.
	if sym, err := lookupSymbol(handle, "zts_free"); err == nil {
		c.symFree = sym
	} else if sym, err := lookupSymbol(handle, "free"); err == nil {
		c.symFree = sym
	} else {
		return nil, fmt.Errorf("treesitter: lookup zts_free/free in %q: %w", path, err)
	}

	// Optional batch capture fast-path (absent on stock system libtree-sitter).
	if sym, err := lookupSymbol(handle, "zts_query_captures_into"); err == nil {
		c.symQueryCapturesInto = sym
	}

	return c, nil
}
