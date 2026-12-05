package treesitter

import (
	"runtime"
	"structs"
	"unsafe"
)

type rawNode struct {
	_       structs.HostLayout
	context [4]uint32
	id      uintptr
	tree    uintptr
}

// Node represents a single node in a syntax Tree.
// It holds a reference to its parent *Tree so Go's GC will not finalize the
// tree while the Node is reachable.
type Node struct {
	tree *Tree
	raw  rawNode
}

// IsNull reports whether n is the zero/null node.
func (n Node) IsNull() bool {
	return n.tree == nil || n.tree.raw == 0 || n.raw.id == 0
}

// IsNamed reports whether n corresponds to a named grammar rule (as opposed to
// an anonymous punctuation/keyword token).
func (n Node) IsNamed() bool {
	return !n.IsNull() && callNodeFlag(n.tree.core.symNodeIsNamed, n.raw)
}

// IsMissing reports whether n was inserted by the parser during error recovery.
func (n Node) IsMissing() bool {
	return !n.IsNull() && callNodeFlag(n.tree.core.symNodeIsMissing, n.raw)
}

// IsExtra reports whether n is an extra node (such as a comment).
func (n Node) IsExtra() bool {
	return !n.IsNull() && callNodeFlag(n.tree.core.symNodeIsExtra, n.raw)
}

// HasError reports whether n or any descendant contains a syntax error.
func (n Node) HasError() bool {
	return !n.IsNull() && callNodeFlag(n.tree.core.symNodeHasError, n.raw)
}

// IsError reports whether n itself is a syntax ERROR node.
func (n Node) IsError() bool {
	return !n.IsNull() && callNodeFlag(n.tree.core.symNodeIsError, n.raw)
}

// Symbol returns the numeric grammar symbol ID of n.
func (n Node) Symbol() uint16 {
	if n.IsNull() {
		return 0
	}
	return callNodeSymbol(n.tree.core.symNodeSymbol, n.raw)
}

// Kind returns the grammar rule name of n (e.g. "function_declaration").
func (n Node) Kind() string {
	if n.IsNull() {
		return ""
	}
	return cString(callNodeType(n.tree.core.symNodeType, n.raw))
}

// StartByte returns the 0-based start byte offset of n in the source.
func (n Node) StartByte() uint32 {
	if n.IsNull() {
		return 0
	}
	return callNodeU32(n.tree.core.symNodeStartByte, n.raw)
}

// EndByte returns the 0-based exclusive end byte offset of n in the source.
func (n Node) EndByte() uint32 {
	if n.IsNull() {
		return 0
	}
	return callNodeU32(n.tree.core.symNodeEndByte, n.raw)
}

// Text returns the slice of source covered by n.
func (n Node) Text(source []byte) string {
	start := int(n.StartByte())
	end := int(n.EndByte())
	if start < 0 || end > len(source) || start > end {
		return ""
	}
	return string(source[start:end])
}

// StartPoint returns the 0-based (row, column) start position of n.
func (n Node) StartPoint() Point {
	if n.IsNull() {
		return Point{}
	}
	return callNodePoint(n.tree.core.symNodeStartPoint, n.raw)
}

// EndPoint returns the 0-based (row, column) end position of n.
func (n Node) EndPoint() Point {
	if n.IsNull() {
		return Point{}
	}
	return callNodePoint(n.tree.core.symNodeEndPoint, n.raw)
}

// ChildCount returns the total number of children (named and anonymous).
func (n Node) ChildCount() uint32 {
	if n.IsNull() {
		return 0
	}
	return callNodeU32(n.tree.core.symNodeChildCount, n.raw)
}

// NamedChildCount returns the number of named children.
func (n Node) NamedChildCount() uint32 {
	if n.IsNull() {
		return 0
	}
	return callNodeU32(n.tree.core.symNodeNamedChildCnt, n.raw)
}

// Child returns the i-th child node (or a null Node if out of bounds).
func (n Node) Child(i uint32) Node {
	if n.IsNull() {
		return Node{}
	}
	return Node{tree: n.tree, raw: callNodeChild(n.tree.core.symNodeChild, n.raw, i)}
}

// NamedChild returns the i-th named child node (or a null Node if out of bounds).
func (n Node) NamedChild(i uint32) Node {
	if n.IsNull() {
		return Node{}
	}
	return Node{tree: n.tree, raw: callNodeChild(n.tree.core.symNodeNamedChild, n.raw, i)}
}

// ChildByFieldName returns the first child with the given grammar field name.
func (n Node) ChildByFieldName(name string) Node {
	if n.IsNull() || len(name) == 0 {
		return Node{}
	}
	out := callNodeChildByField(n.tree.core.symNodeChildByField, n.raw, unsafe.StringData(name), uint32(len(name)))
	runtime.KeepAlive(name)
	return Node{tree: n.tree, raw: out}
}

// Parent returns the parent node (or a null Node for the root).
func (n Node) Parent() Node {
	return n.unaryNav(n.tree.core.symNodeParent)
}

// NextSibling returns the next sibling node.
func (n Node) NextSibling() Node {
	return n.unaryNav(n.tree.core.symNodeNextSibling)
}

// PrevSibling returns the previous sibling node.
func (n Node) PrevSibling() Node {
	return n.unaryNav(n.tree.core.symNodePrevSibling)
}

// NextNamedSibling returns the next named sibling node.
func (n Node) NextNamedSibling() Node {
	return n.unaryNav(n.tree.core.symNodeNextNamedSib)
}

// PrevNamedSibling returns the previous named sibling node.
func (n Node) PrevNamedSibling() Node {
	return n.unaryNav(n.tree.core.symNodePrevNamedSib)
}

func (n Node) unaryNav(sym uintptr) Node {
	if n.IsNull() {
		return Node{}
	}
	return Node{tree: n.tree, raw: callNodeNav(sym, n.raw)}
}

// DescendantForByteRange returns the smallest node within n spanning [start, end).
func (n Node) DescendantForByteRange(start, end uint32) Node {
	if n.IsNull() {
		return Node{}
	}
	return Node{tree: n.tree, raw: callNodeDescRange(n.tree.core.symNodeDescForRange, n.raw, start, end)}
}

// NamedDescendantForByteRange returns the smallest named node within n spanning [start, end).
func (n Node) NamedDescendantForByteRange(start, end uint32) Node {
	if n.IsNull() {
		return Node{}
	}
	return Node{tree: n.tree, raw: callNodeDescRange(n.tree.core.symNodeNamedDescRange, n.raw, start, end)}
}

// SExpr returns the S-expression representation of the subtree rooted at n.
func (n Node) SExpr() string {
	if n.IsNull() {
		return ""
	}
	s := callNodeString(n.tree.core.symNodeString, n.raw)
	if s == 0 {
		return ""
	}
	out := cString(s)
	callFree(n.tree.core.symFree, s)
	return out
}
