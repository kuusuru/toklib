package main

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// GTMetrix slice 2: shell must not build HomeData, /api/home builds once per
// 30s TTL window (singleflight), and syncCatalog invalidation forces a rebuild.
func TestPerfHomeCacheTTLAndSingleflight(t *testing.T) {
	env := newTestEnv(t, "")
	for i := range 500 {
		id := fmt.Sprintf("77%017d", i)
		if _, err := env.st.catalogPutPublished(Drama{ID: id, Title: fmt.Sprintf("Perf Drama %d", i), NumVideos: 10, Views: int64(i)}, "theme:10", 0); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()

	// Shell: 200 and zero HomeData builds (it only needs the notice).
	if resp, _ := getBody(t, env.app.URL+"/", nil); resp.StatusCode != 200 {
		t.Fatalf("shell status=%d", resp.StatusCode)
	}
	if env.svc.homeBuilds != 0 {
		t.Fatalf("shell built HomeData %d times, want 0", env.svc.homeBuilds)
	}

	// First /api/home builds once; a second call within TTL reuses it.
	first, _ := getBody(t, env.app.URL+"/api/home", nil)
	if first.StatusCode != 200 {
		t.Fatalf("/api/home status=%d", first.StatusCode)
	}
	if env.svc.homeBuilds != 1 {
		t.Fatalf("first /api/home builds=%d, want 1", env.svc.homeBuilds)
	}
	second, body2 := getBody(t, env.app.URL+"/api/home", nil)
	if second.StatusCode != 200 || env.svc.homeBuilds != 1 {
		t.Fatalf("cached /api/home status=%d builds=%d, want 200 and 1", second.StatusCode, env.svc.homeBuilds)
	}
	if len(body2) == 0 {
		t.Fatal("cached /api/home empty body")
	}

	// Concurrent cold-cache calls coalesce to one build.
	env.svc.invalidateHomeCache()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := env.svc.homeJSON(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if env.svc.homeBuilds != 2 {
		t.Fatalf("after 8 concurrent homeJSON builds=%d, want 2", env.svc.homeBuilds)
	}

	// Expired entry rebuilds; explicit invalidation rebuilds.
	env.svc.homeMu.Lock()
	env.svc.homeAt = time.Now().Add(-homeCacheTTL - time.Second)
	env.svc.homeMu.Unlock()
	if _, err := env.svc.homeJSON(ctx); err != nil {
		t.Fatal(err)
	}
	if env.svc.homeBuilds != 3 {
		t.Fatalf("after TTL expiry builds=%d, want 3", env.svc.homeBuilds)
	}
	env.svc.invalidateHomeCache()
	if _, err := env.svc.homeJSON(ctx); err != nil {
		t.Fatal(err)
	}
	if env.svc.homeBuilds != 4 {
		t.Fatalf("after invalidateHomeCache builds=%d, want 4", env.svc.homeBuilds)
	}
}
