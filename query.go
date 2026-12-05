package treesitter

import (
	"fmt"
	"math"
	"regexp"
	"runtime"
	"structs"
	"unsafe"
)

// CaptureSpan is a zero-copy POD struct filled directly by C during batch query
// and syntax highlighting execution.
type CaptureSpan struct {
	_            structs.HostLayout
	StartByte    uint32
	EndByte      uint32
	CaptureID    uint32
	PatternIndex uint32
}

type rawPredicateStep struct {
	_        structs.HostLayout
	stepType uint32
	valueID  uint32
}

const (
	predStepDone    = 0
	predStepCapture = 1
	predStepString  = 2
)

type queryPredicate struct {
	op        string
	captureID uint32
	values    []string
	re        *regexp.Regexp
}

// QueryError describes a syntax or semantic error in an S-expression query.
type QueryError struct {
	Offset uint32
	Kind   string
}

func (e *QueryError) Error() string {
	return fmt.Sprintf("treesitter: query %s error at byte offset %d", e.Kind, e.Offset)
}

func queryErrorKind(code uint32) string {
	switch code {
	case 1:
		return "syntax"
	case 2:
		return "node-type"
	case 3:
		return "field"
	case 4:
		return "capture"
	case 5:
		return "structure"
	case 6:
		return "language"
	default:
		return fmt.Sprintf("unknown(%d)", code)
	}
}

// Query is a compiled Tree-sitter S-expression query (such as highlights.scm).
type Query struct {
	core       *coreRuntime
	raw        uintptr
	captures   []string
	predicates [][]queryPredicate
}

// NewQuery compiles an S-expression query against lang. Call Close when done.
func NewQuery(lang *Language, source string) (*Query, error) {
	if lang == nil || lang.raw == 0 {
		return nil, fmt.Errorf("treesitter: nil language")
	}
	srcPtr := &emptyByte
	if len(source) > 0 {
		srcPtr = unsafe.StringData(source)
	}
	var errOff, errType uint32
	raw := callQueryNew(lang.core.symQueryNew, lang.raw, srcPtr, uint32(len(source)), &errOff, &errType)
	runtime.KeepAlive(source)
	if raw == 0 {
		return nil, &QueryError{Offset: errOff, Kind: queryErrorKind(errType)}
	}

	q := &Query{core: lang.core, raw: raw}
	runtime.SetFinalizer(q, (*Query).Close)
	q.loadMetadata()
	return q, nil
}

func (q *Query) loadMetadata() {
	capCount := callQueryU32(q.core.symQueryCaptureCount, q.raw)
	q.captures = make([]string, capCount)
	for i := range capCount {
		var n uint32
		s := callQueryNameForID(q.core.symQueryCaptureName, q.raw, i, &n)
		q.captures[i] = foreignString(s, n)
	}

	strCount := callQueryU32(q.core.symQueryStringCount, q.raw)
	stringsTable := make([]string, strCount)
	for i := range strCount {
		var n uint32
		s := callQueryNameForID(q.core.symQueryStringValue, q.raw, i, &n)
		stringsTable[i] = foreignString(s, n)
	}

	patCount := callQueryU32(q.core.symQueryPatternCount, q.raw)
	q.predicates = make([][]queryPredicate, patCount)
	for p := range patCount {
		var count uint32
		stepsPtr := callQueryPredicates(q.core.symQueryPredicates, q.raw, p, &count)
		if stepsPtr == 0 || count == 0 {
			continue
		}
		steps := unsafe.Slice((*rawPredicateStep)(foreignPtr(stepsPtr)), count)
		q.predicates[p] = parsePredicates(steps, stringsTable)
	}
}

func parsePredicates(steps []rawPredicateStep, stringsTable []string) []queryPredicate {
	var preds []queryPredicate
	for i := 0; i < len(steps); {
		end := i
		for end < len(steps) && steps[end].stepType != predStepDone {
			end++
		}
		group := steps[i:end]
		i = end + 1
		if len(group) < 3 || group[0].stepType != predStepString || group[1].stepType != predStepCapture {
			continue
		}
		op := stringsTable[group[0].valueID]
		capID := group[1].valueID
		switch op {
		case "eq?", "not-eq?", "any-of?", "not-any-of?":
			vals := make([]string, 0, len(group)-2)
			allStr := true
			for _, st := range group[2:] {
				if st.stepType != predStepString {
					allStr = false
					break
				}
				vals = append(vals, stringsTable[st.valueID])
			}
			if allStr && len(vals) > 0 {
				preds = append(preds, queryPredicate{op: op, captureID: capID, values: vals})
			}
		case "match?", "not-match?":
			if len(group) == 3 && group[2].stepType == predStepString {
				pattern := stringsTable[group[2].valueID]
				if re, err := regexp.Compile(pattern); err == nil {
					preds = append(preds, queryPredicate{op: op, captureID: capID, re: re})
				}
			}
		}
	}
	return preds
}

// Close releases the underlying native TSQuery.
func (q *Query) Close() {
	if q == nil || q.raw == 0 {
		return
	}
	raw := q.raw
	q.raw = 0
	runtime.SetFinalizer(q, nil)
	callQueryDelete(q.core.symQueryDelete, raw)
}

// CaptureNames returns the list of capture names indexed by CaptureSpan.CaptureID.
func (q *Query) CaptureNames() []string {
	if q == nil {
		return nil
	}
	return q.captures
}

// CaptureName returns the capture name for id (e.g. "keyword", "function").
func (q *Query) CaptureName(id uint32) string {
	if q == nil || int(id) >= len(q.captures) {
		return ""
	}
	return q.captures[id]
}

// PatternCount returns the number of patterns in the query.
func (q *Query) PatternCount() uint32 {
	if q == nil || q.raw == 0 {
		return 0
	}
	return callQueryU32(q.core.symQueryPatternCount, q.raw)
}

// CapturesInto runs the query over [startByte, endByte) into dst with zero Go
// heap allocations. Pass endByte == 0 to query through the end of the document.
// Returns (written, total); if total > len(dst), grow dst to total and retry.
func (q *Query) CapturesInto(root Node, startByte, endByte uint32, dst []CaptureSpan) (int, int) {
	if q == nil || q.raw == 0 || root.IsNull() {
		return 0, 0
	}
	if endByte == 0 {
		endByte = math.MaxUint32
	}
	if q.core.symQueryCapturesInto != 0 {
		var dstPtr *CaptureSpan
		if len(dst) > 0 {
			dstPtr = unsafe.SliceData(dst)
		}
		var total uint32
		written := callQueryCapturesInto(
			q.core.symQueryCapturesInto,
			q.raw,
			root.raw,
			startByte,
			endByte,
			dstPtr,
			uint32(len(dst)),
			&total,
		)
		runtime.KeepAlive(dst)
		return int(written), int(total)
	}

	// Fallback for stock system libtree-sitter without zts_query_captures_into.
	cur := callQueryCursorNew(q.core.symQueryCursorNew)
	if cur == 0 {
		return 0, 0
	}
	defer callQueryCursorDelete(q.core.symQueryCursorDelete, cur)
	if startByte > 0 || endByte < math.MaxUint32 {
		callQueryCursorSetByteRange(q.core.symQueryCursorSetByteRange, cur, startByte, endByte)
	}
	callQueryCursorExec(q.core.symQueryCursorExec, cur, q.raw, root.raw)

	var (
		match   rawQueryMatch
		capIdx  uint32
		written int
		total   int
	)
	for callQueryCursorNextCapture(q.core.symQueryCursorNextCapture, cur, &match, &capIdx) {
		if written < len(dst) && match.captures != 0 {
			caps := unsafe.Slice((*rawQueryCapture)(foreignPtr(match.captures)), match.captureCount)
			item := caps[capIdx]
			dst[written] = CaptureSpan{
				StartByte:    callNodeU32(q.core.symNodeStartByte, item.node),
				EndByte:      callNodeU32(q.core.symNodeEndByte, item.node),
				CaptureID:    item.index,
				PatternIndex: uint32(match.patternIndex),
			}
			written++
		}
		total++
	}
	return written, total
}

// Captures runs the query over [startByte, endByte) and returns all matching
// CaptureSpans. Pass endByte == 0 to query the entire subtree.
func (q *Query) Captures(root Node, startByte, endByte uint32) []CaptureSpan {
	buf := make([]CaptureSpan, 256)
	n, total := q.CapturesInto(root, startByte, endByte, buf)
	if total <= len(buf) {
		return buf[:n]
	}
	buf = make([]CaptureSpan, total)
	n, _ = q.CapturesInto(root, startByte, endByte, buf)
	return buf[:n]
}

// FilterPredicates filters spans in place against any compiled #eq?, #not-eq?,
// #match?, #not-match?, #any-of?, and #not-any-of? predicates using source.
func (q *Query) FilterPredicates(spans []CaptureSpan, source []byte) []CaptureSpan {
	if q == nil || len(spans) == 0 {
		return spans
	}
	out := spans[:0]
	for _, sp := range spans {
		if q.matchPredicates(sp, source) {
			out = append(out, sp)
		}
	}
	return out
}

func (q *Query) matchPredicates(sp CaptureSpan, source []byte) bool {
	if int(sp.PatternIndex) >= len(q.predicates) {
		return true
	}
	preds := q.predicates[sp.PatternIndex]
	if len(preds) == 0 {
		return true
	}
	if int(sp.EndByte) > len(source) || sp.StartByte > sp.EndByte {
		return false
	}
	text := source[sp.StartByte:sp.EndByte]
	for _, p := range preds {
		if p.captureID != sp.CaptureID {
			continue
		}
		switch p.op {
		case "eq?":
			if string(text) != p.values[0] {
				return false
			}
		case "not-eq?":
			if string(text) == p.values[0] {
				return false
			}
		case "any-of?":
			matched := false
			s := string(text)
			for _, v := range p.values {
				if s == v {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		case "not-any-of?":
			s := string(text)
			for _, v := range p.values {
				if s == v {
					return false
				}
			}
		case "match?":
			if !p.re.Match(text) {
				return false
			}
		case "not-match?":
			if p.re.Match(text) {
				return false
			}
		}
	}
	return true
}

// HighlightInto runs the query over [startByte, endByte) into dst and evaluates
// query predicates against source, returning the filtered slice backed by dst.
func (q *Query) HighlightInto(root Node, source []byte, startByte, endByte uint32, dst []CaptureSpan) ([]CaptureSpan, int) {
	n, total := q.CapturesInto(root, startByte, endByte, dst)
	return q.FilterPredicates(dst[:n], source), total
}

// Highlight runs the query over [startByte, endByte) and filters predicates
// against source, returning ready-to-render highlight spans.
func (q *Query) Highlight(root Node, source []byte, startByte, endByte uint32) []CaptureSpan {
	return q.FilterPredicates(q.Captures(root, startByte, endByte), source)
}
