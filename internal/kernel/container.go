package kernel

import "sync"

// Container is a minimal DI container: register/get by name.
type Container struct {
	mu    sync.RWMutex
	items map[string]any
}

func NewContainer() *Container { return &Container{items: map[string]any{}} }

func (c *Container) Register(name string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[name] = v
}

func (c *Container) Get(name string) (any, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	v, ok := c.items[name]
	return v, ok
}

func (c *Container) MustGet(name string) any {
	v, _ := c.Get(name)
	return v
}
