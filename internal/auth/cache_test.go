package auth

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTTLCache_GetSetDeleteExpire(t *testing.T) {
	c := newTTLCache[int64, string](40*time.Millisecond, hashInt64)

	if _, ok := c.get(42); ok {
		t.Fatal("expected miss on empty cache")
	}

	c.set(42, "active")
	if v, ok := c.get(42); !ok || v != "active" {
		t.Fatalf("got (%q, %v), want (active, true)", v, ok)
	}

	c.delete(42)
	if _, ok := c.get(42); ok {
		t.Fatal("expected miss after delete")
	}

	c.set(99, "trial")
	time.Sleep(55 * time.Millisecond)
	if _, ok := c.get(99); ok {
		t.Fatal("expected miss after TTL expiration")
	}
}

func TestTTLCache_DeleteIfAndConcurrency(t *testing.T) {
	c := newTTLCache[uuid.UUID, jtiCacheEntry](time.Second, hashUUID)
	id1, id2, id3 := uuid.New(), uuid.New(), uuid.New()
	c.set(id1, jtiCacheEntry{active: true, deviceID: "dev-1"})
	c.set(id2, jtiCacheEntry{active: true, deviceID: "dev-1"})
	c.set(id3, jtiCacheEntry{active: true, deviceID: "dev-2"})

	c.deleteIf(func(_ uuid.UUID, v jtiCacheEntry) bool {
		return v.deviceID == "dev-1"
	})

	if _, ok := c.get(id1); ok {
		t.Fatal("expected id1 evicted")
	}
	if _, ok := c.get(id2); ok {
		t.Fatal("expected id2 evicted")
	}
	if _, ok := c.get(id3); !ok {
		t.Fatal("expected id3 retained")
	}

	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id := uuid.New()
			for i := 0; i < 100; i++ {
				c.set(id, jtiCacheEntry{active: true, deviceID: "dev-conc"})
				c.get(id)
				if i%10 == 0 {
					c.delete(id)
				}
			}
		}(g)
	}
	wg.Wait()
}