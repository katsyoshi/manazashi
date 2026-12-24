package symbols

/*
#include <stddef.h>

// Provided by the Tree-sitter runtime linked through go-tree-sitter.
extern void ts_set_allocator(
	void *(*new_malloc)(size_t),
	void *(*new_calloc)(size_t, size_t),
	void *(*new_realloc)(void *, size_t),
	void (*new_free)(void *));

static void use_c_allocator(void) {
	ts_set_allocator(NULL, NULL, NULL, NULL);
}
*/
import "C"

// go-tree-sitter installs allocator callbacks that cross from C into Go for
// every allocation. Restore the C library defaults before any parser exists.
// The binding also frees with C.free, so both sides keep using one heap.
func init() {
	C.use_c_allocator()
}
