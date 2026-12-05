package treesitter

import (
	"runtime"
	"structs"
)

type rawTreeCursor struct {
	_       structs.HostLayout
	tree    uintptr
	id      uintptr
	context [3]uint32
}

// TreeCursor walks a syntax Tree efficiently without heap-allocating native
// cursor state.
type TreeCursor struct {
	tree   *Tree
	raw    rawTreeCursor
	closed bool
}

// Walk creates a new TreeCursor positioned at n. Call Close when done.
func (n Node) Walk() *TreeCursor {
	if n.IsNull() {
		return nil
	}
	c := &TreeCursor{
		tree: n.tree,
		raw:  callCursorNew(n.tree.core.symCursorNew, n.raw),
	}
	runtime.SetFinalizer(c, (*TreeCursor).Close)
	return c
}

// Close releases the underlying native TSTreeCursor.
func (c *TreeCursor) Close() {
	if c == nil || c.closed || c.tree == nil {
		return
	}
	c.closed = true
	runtime.SetFinalizer(c, nil)
	callCursorDelete(c.tree.core.symCursorDelete, &c.raw)
}

// Reset repositions the cursor to n.
func (c *TreeCursor) Reset(n Node) {
	if c == nil || c.closed || n.IsNull() {
		return
	}
	c.tree = n.tree
	callCursorReset(c.tree.core.symCursorReset, &c.raw, n.raw)
}

// Node returns the Node at the cursor's current position.
func (c *TreeCursor) Node() Node {
	if c == nil || c.closed || c.tree == nil {
		return Node{}
	}
	return Node{tree: c.tree, raw: callCursorCurrentNode(c.tree.core.symCursorCurrentNode, &c.raw)}
}

// FieldName returns the grammar field name of the cursor's current node, or "".
func (c *TreeCursor) FieldName() string {
	if c == nil || c.closed || c.tree == nil {
		return ""
	}
	return cString(callCursorCurrentFieldName(c.tree.core.symCursorCurrentFieldName, &c.raw))
}

// GotoParent moves to the parent of the current node.
func (c *TreeCursor) GotoParent() bool {
	if c == nil || c.closed || c.tree == nil {
		return false
	}
	return callCursorMove(c.tree.core.symCursorGotoParent, &c.raw)
}

// GotoFirstChild moves to the first child of the current node.
func (c *TreeCursor) GotoFirstChild() bool {
	if c == nil || c.closed || c.tree == nil {
		return false
	}
	return callCursorMove(c.tree.core.symCursorGotoFirstChild, &c.raw)
}

// GotoNextSibling moves to the next sibling of the current node.
func (c *TreeCursor) GotoNextSibling() bool {
	if c == nil || c.closed || c.tree == nil {
		return false
	}
	return callCursorMove(c.tree.core.symCursorGotoNextSibling, &c.raw)
}

// GotoFirstChildForByte moves to the first child extending beyond byteOffset,
// returning its child index or -1 if none.
func (c *TreeCursor) GotoFirstChildForByte(byteOffset uint32) int64 {
	if c == nil || c.closed || c.tree == nil {
		return -1
	}
	return callCursorChildForByte(c.tree.core.symCursorGotoChildForByte, &c.raw, byteOffset)
}
