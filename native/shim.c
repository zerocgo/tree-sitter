#include <stdint.h>
#include <stdlib.h>

#include "tree_sitter/api.h"

#if defined(_WIN32)
#define ZTS_EXPORT __declspec(dllexport)
#else
#define ZTS_EXPORT __attribute__((visibility("default")))
#endif

typedef struct ZTSCaptureSpan {
  uint32_t start_byte;
  uint32_t end_byte;
  uint32_t capture_id;
  uint32_t pattern_index;
} ZTSCaptureSpan;

/* Cross-CRT safe free() for pointers returned by ts_node_string / ts_tree_get_changed_ranges. */
ZTS_EXPORT void zts_free(void *ptr) {
  if (ptr) free(ptr);
}

/*
 * Optional hot batch fast-path: executes `q` over `[start_byte, end_byte)` in a
 * single FFI call, writing captured spans directly into Go memory.
 */
ZTS_EXPORT uint32_t zts_query_captures_into(
    const TSQuery *q,
    TSNode node,
    uint32_t start_byte,
    uint32_t end_byte,
    ZTSCaptureSpan *out_spans,
    uint32_t cap,
    uint32_t *out_total) {
  if (!q || ts_node_is_null(node)) {
    if (out_total) *out_total = 0;
    return 0;
  }
  TSQueryCursor *cursor = ts_query_cursor_new();
  if (!cursor) {
    if (out_total) *out_total = 0;
    return 0;
  }
  if (start_byte > 0 || end_byte < UINT32_MAX) {
    ts_query_cursor_set_byte_range(cursor, start_byte, end_byte);
  }
  ts_query_cursor_exec(cursor, q, node);

  TSQueryMatch match;
  uint32_t capture_index = 0;
  uint32_t total = 0;
  uint32_t written = 0;
  while (ts_query_cursor_next_capture(cursor, &match, &capture_index)) {
    const TSQueryCapture *cap_item = &match.captures[capture_index];
    if (written < cap && out_spans) {
      out_spans[written].start_byte = ts_node_start_byte(cap_item->node);
      out_spans[written].end_byte = ts_node_end_byte(cap_item->node);
      out_spans[written].capture_id = cap_item->index;
      out_spans[written].pattern_index = (uint32_t)match.pattern_index;
      written++;
    }
    total++;
  }
  ts_query_cursor_delete(cursor);
  if (out_total) *out_total = total;
  return written;
}
