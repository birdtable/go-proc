package gitrun

import (
	"fmt"
	"testing"
)

// TestTheCacheHoldsAtMostItsSize: a cache past its size drops the oldest key put first, a key put
// again keeps its place and takes the new value, and the tree cache's size is maxTrees.
//
// What it costs when this fails: a long-running caller that reads the tree of every commit holds
// every listing it read, 4 MiB each, until it runs out of memory.
func TestTheCacheHoldsAtMostItsSize(t *testing.T) {
	t.Parallel()
	c := newCache[int](3)
	for i, k := range []string{"a", "b", "c", "a", "d"} {
		c.put(k, i)
	}
	c.put("b", 5)
	for k, want := range map[string]int{"b": 5, "c": 2, "d": 4} {
		if v, ok := c.get(k); !ok || v != want {
			t.Errorf("%s: %d, %t, want %d", k, v, ok, want)
		}
	}
	if _, ok := c.get("a"); ok || len(c.vals) != 3 || len(c.order) != 3 {
		t.Errorf("a, put first and again before d, is still held, or the cache holds %d values and %d keys", len(c.vals), len(c.order))
	}
	trees := newCache[[]byte](maxTrees)
	for i := range 2 * maxTrees {
		trees.put(fmt.Sprint(i), []byte{byte(i)})
	}
	if len(trees.vals) != maxTrees || len(trees.order) != maxTrees || maxTrees != 64 {
		t.Errorf("the tree cache holds %d values at a size of %d, want 64", len(trees.vals), maxTrees)
	}
	if _, ok := trees.get(fmt.Sprint(maxTrees - 1)); ok {
		t.Errorf("the tree cache still holds a key put %d puts ago", maxTrees+1)
	}
}
