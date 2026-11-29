package gitrun

import "sync"

// maxTrees is how many commits' listings a Git keeps: a listing is the commit's whole tree, up to
// the listing cap, so the cache is held to a count and drops the oldest first.
const maxTrees = 64

// cache is at most size values by key, the oldest put dropped first. A key put again keeps its place
// and takes the new value. It is safe for concurrent use. What get answers is the value as put, which
// the caller copies before it hands it on.
type cache[V any] struct {
	mu    sync.Mutex
	size  int
	vals  map[string]V
	order []string
}

func newCache[V any](size int) *cache[V] {
	return &cache[V]{size: size, vals: make(map[string]V, size)}
}

func (c *cache[V]) get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.vals[key]
	return v, ok
}

func (c *cache[V]) put(key string, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.vals[key]; !ok {
		if len(c.order) == c.size {
			delete(c.vals, c.order[0])
			c.order = c.order[1:]
		}
		c.order = append(c.order, key)
	}
	c.vals[key] = v
}
