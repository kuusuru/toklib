package main

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestDramaPagePaintsHeroBeforeEpisodes proves the drama page streams: the hero is
// readable while the slow episode fetch is still running, and the episodes arrive in
// the same response afterwards. Without the early flush the whole body waits for the
// series call, which is what made a cold drama look like a dead tap.
func TestDramaPagePaintsHeroBeforeEpisodes(t *testing.T) {
	// Same fake worker, except the episode reply is held back for two seconds.
	slow := strings.Replace(stage2WorkerScript,
		"if (String(r.arg) !== mainID) return reply({ ok: false, error: 'unknown drama' });",
		`if (String(r.arg) !== mainID) return reply({ ok: false, error: 'unknown drama' });
    return setTimeout(() => { const items = []; for (let n = 1; n <= total; n++) items.push(epItem(n)); reply({ ok: true, kind: 'episodes', items, drama_id: r.arg, total, pages: 1, incomplete: false, warning: '', cookies: cookie, user_agent: 'FakeUA/1.0' }); }, 2000);`, 1)
	if slow == stage2WorkerScript {
		t.Fatal("slow worker script was not built")
	}
	env := newStage2TestEnvWorker(t, "active", slow)
	id := catalogMainID
	if _, err := env.st.catalogPutPublished(Drama{ID: id, Title: "Slow Drama", NumVideos: 116, Cover: "/s/d/" + id}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	resp, err := http.Get(env.app.URL + "/drama/" + id)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)
	var head strings.Builder
	for !strings.Contains(head.String(), `id="dramaTitle"`) {
		line, rerr := br.ReadString('\n')
		head.WriteString(line)
		if rerr != nil {
			t.Fatalf("hero never arrived: %v (got %q)", rerr, head.String())
		}
	}
	if waited := time.Since(start); waited > 1200*time.Millisecond {
		t.Fatalf("hero took %v, so it waited for the episodes instead of streaming", waited)
	}
	if !strings.Contains(head.String(), "Slow Drama") {
		t.Fatalf("hero missing the catalog title: %q", head.String())
	}
	rest, rerr := io.ReadAll(br)
	if rerr != nil {
		t.Fatal(rerr)
	}
	body := head.String() + string(rest)
	for _, want := range []string{`id="epGrid"`, "Play episode 1", "</html>"} {
		if !strings.Contains(body, want) {
			t.Fatalf("streamed page missing %q", want)
		}
	}
}

// TestDramaPageBoundedWhenSeriesHangs proves a drama page never waits on the upstream
// series call longer than dramaSeriesDeadline: the page finishes with the retry note,
// and the call keeps running off the request so the cache is warmed for the next visit.
func TestDramaPageBoundedWhenSeriesHangs(t *testing.T) {
	// The episode reply is held back for a second, far longer than the page deadline.
	slow := strings.Replace(stage2WorkerScript,
		"if (String(r.arg) !== mainID) return reply({ ok: false, error: 'unknown drama' });",
		`if (String(r.arg) !== mainID) return reply({ ok: false, error: 'unknown drama' });
    return setTimeout(() => { const items = []; for (let n = 1; n <= total; n++) items.push(epItem(n)); reply({ ok: true, kind: 'episodes', items, drama_id: r.arg, total, pages: 1, incomplete: false, warning: '', cookies: cookie, user_agent: 'FakeUA/1.0' }); }, 1000);`, 1)
	if slow == stage2WorkerScript {
		t.Fatal("slow worker script was not built")
	}
	env := newStage2TestEnvWorker(t, "active", slow)
	id := catalogMainID
	if _, err := env.st.catalogPutPublished(Drama{ID: id, Title: "Slow Drama", NumVideos: 116, Cover: "/s/d/" + id}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	old := dramaSeriesDeadline
	dramaSeriesDeadline = 300 * time.Millisecond
	t.Cleanup(func() { dramaSeriesDeadline = old })

	start := time.Now()
	resp, err := http.Get(env.app.URL + "/drama/" + id)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(resp.Body)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if waited := time.Since(start); waited > 800*time.Millisecond {
		t.Fatalf("drama page waited %v on the series call, so the deadline did not bound it", waited)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), "Try loading episodes again") {
		t.Fatalf("page did not render the retry action")
	}
	// The abandoned call keeps running and fills the cache, so the next visit is fast.
	var ds DramaSeries
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, _, found, err := env.st.CacheGet("series:"+dramaSeriesID(id), &ds); err == nil && found && len(ds.Parts) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background series call never warmed the cache")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Let the background goroutine return before the test tears its worker down.
	time.Sleep(100 * time.Millisecond)
}
