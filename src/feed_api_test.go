package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestAPIFeedServesFeedPaging: the feed page's infinite scroll fetches /api/feed with
// the ids already on screen as ?exclude=. The route must answer the same JSON contract
// as /admin/api/feed (id, play, cover, handle, caption) and honour the exclusion, so
// load-more stops 404ing.
func TestAPIFeedServesFeedPaging(t *testing.T) {
	worker := strings.Replace(stage2WorkerScript,
		"  return reply({ ok: false, error: 'unexpected command' });",
		`  if (r.mode === 'feed') return reply({ ok: true, kind: 'feed', items: [epItem(11), epItem(12), epItem(13)], cookies: cookie, user_agent: 'FakeUA/1.0' });
  return reply({ ok: false, error: 'unexpected command' });`, 1)
	if worker == stage2WorkerScript {
		t.Fatal("feed worker script was not built")
	}
	env := newStage2TestEnvWorker(t, "active", worker)
	env.signInMedia(t)

	status, body := env.get(t, "/api/feed")
	if status != http.StatusOK {
		t.Fatalf("GET /api/feed = %d %s", status, body)
	}
	var page struct {
		Items []struct {
			ID      string `json:"id"`
			Play    string `json:"play"`
			Cover   string `json:"cover"`
			Handle  string `json:"handle"`
			Caption string `json:"caption"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("feed JSON: %v (%s)", err, body)
	}
	if len(page.Items) == 0 {
		t.Fatalf("feed returned no items: %s", body)
	}
	first := page.Items[0]
	if first.ID == "" || !strings.HasPrefix(first.Play, "/s/v/") || !strings.HasPrefix(first.Cover, "/s/c/") {
		t.Fatalf("feed item contract broken: %+v", first)
	}

	// The same page with the first id excluded must not repeat it.
	status, body = env.get(t, "/api/feed?exclude="+first.ID)
	if status != http.StatusOK {
		t.Fatalf("GET /api/feed?exclude = %d %s", status, body)
	}
	if strings.Contains(body, `"id":"`+first.ID+`"`) {
		t.Fatalf("excluded id %s came back: %s", first.ID, body)
	}
}

// TestAPIFeedSameGateAsFeed: /api/feed carries creator handles, so a forwarded
// signed-out request gets nothing, exactly like /admin/api/feed.
func TestAPIFeedSameGateAsFeed(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for _, path := range []string{"/admin/api/feed", "/api/feed"} {
		if resp := tunnelDo(t, env, "GET", path, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("signed-out %s = %d, want 404", path, resp.StatusCode)
		}
	}
}
