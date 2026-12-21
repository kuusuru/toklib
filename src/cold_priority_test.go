package main

import (
	"container/heap"
	"strings"
	"testing"
	"time"
)

// TestColdJobHeapPriorityOrder: workers pop play_count_7d first, then featured, then
// episode order, then start order (seq) — the old channel was pure FIFO by start.
func TestColdJobHeapPriorityOrder(t *testing.T) {
	h := &coldJobHeap{
		{episodeID: "hot-2", dramaID: "d-hot", number: 2, playCount: 5, seq: 3},
		{episodeID: "feat-1", dramaID: "d-feat", number: 1, playCount: 5, featured: true, seq: 9},
		{episodeID: "hot-1", dramaID: "d-hot", number: 1, playCount: 5, seq: 8},
		{episodeID: "cold-1", dramaID: "d-cold", number: 1, playCount: 0, seq: 0},
		{episodeID: "cold-unknown", dramaID: "d-cold", number: 0, playCount: 0, seq: 1},
		{episodeID: "feat-cold", dramaID: "d-feat0", number: 5, playCount: 0, featured: true, seq: 2},
		{episodeID: "feat-first", dramaID: "d-feat", number: 1, playCount: 5, featured: true, seq: 1},
	}
	heap.Init(h)
	var got []string
	for h.Len() > 0 {
		got = append(got, heap.Pop(h).(coldJob).episodeID)
	}
	want := []string{"feat-first", "feat-1", "hot-1", "hot-2", "feat-cold", "cold-1", "cold-unknown"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("pop order = %v, want %v", got, want)
	}
}

// TestSortedColdEpisodesEpisodeOrder: the queue gets episodes in watch-page order
// (partLess), de-duplicated, unknown numbers last, final episode last.
func TestSortedColdEpisodesEpisodeOrder(t *testing.T) {
	parts := []Part{
		{Number: 2, Video: Video{ID: "v2"}},
		{Number: 1, Video: Video{ID: "v1"}},
		{Number: 1, Video: Video{ID: "v1"}},
		{Number: 0, Video: Video{ID: "v-unknown", CreatedAt: 999}},
		{Number: 1, Final: true, Video: Video{ID: "v-final"}},
	}
	got := sortedColdEpisodes(parts)
	var ids []string
	var nums []int
	for _, ep := range got {
		ids = append(ids, ep.ID)
		nums = append(nums, ep.Number)
	}
	if strings.Join(ids, ",") != "v1,v2,v-unknown,v-final" {
		t.Fatalf("episode ids = %v (numbers %v), want [v1 v2 v-unknown v-final]", ids, nums)
	}
	for i, want := range []int{1, 2, 0, 1} {
		if nums[i] != want {
			t.Fatalf("episode numbers = %v, want [1 2 0 1]", nums)
		}
	}
}

func insertColdPriorityDrama(t *testing.T, st *Store, id string, views int64) {
	t.Helper()
	_, err := st.db.Exec(`INSERT INTO drama_catalog(id,title,data,views,first_seen,last_seen,updated_at) VALUES(?,?,?,?,?,?,?)`,
		id, "Drama "+id, `{"id":"`+id+`"}`, views, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
}

func insertPlay(t *testing.T, st *Store, dramaID, videoID string, at time.Time) {
	t.Helper()
	if _, err := st.db.Exec(`INSERT INTO play_events(drama_id,video_id,played_at) VALUES(?,?,?)`, dramaID, videoID, at.Unix()); err != nil {
		t.Fatal(err)
	}
}

// TestArchiveNextDramaPriority: the sweep picks most-played first, featured first on a
// play tie, then least recently swept — and a play older than seven days does not count.
func TestArchiveNextDramaPriority(t *testing.T) {
	st, err := OpenStore(t.TempDir() + "/priority.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()

	for _, id := range []string{"d-hot", "d-feat-low", "d-feat-none", "d-plain", "d-old"} {
		insertColdPriorityDrama(t, st, id, 100)
	}
	for i := range 5 {
		insertPlay(t, st, "d-hot", "hot-"+string(rune('a'+i)), now.Add(-time.Hour))
	}
	insertPlay(t, st, "d-feat-low", "fl-1", now.Add(-time.Hour))
	insertPlay(t, st, "d-plain", "stale-1", now.Add(-8*24*time.Hour)) // outside the 7-day window

	res, err := st.db.Exec(`INSERT INTO genres(slug,name,created_at,updated_at) VALUES('featured-genre','Featured',?,?)`, now.Unix(), now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	gid, _ := res.LastInsertId()
	for _, id := range []string{"d-feat-low", "d-feat-none"} {
		if _, err := st.db.Exec(`INSERT INTO drama_genres(drama_id,genre_id) VALUES(?,?)`, id, gid); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetAdminSetting(featuredShelfEnabledKey, "1"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAdminSetting(featuredShelfGenreKey, "featured-genre"); err != nil {
		t.Fatal(err)
	}
	// d-old was swept two hours ago but still has a pending episode, so it stays
	// eligible and must come after never-swept dramas at equal priority.
	if err := st.ArchiveTouchDrama("d-old", now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`INSERT INTO cold_archive(episode_id,drama_id,status,attempts,updated_at) VALUES('old-ep1','d-old','pending',0,?)`, now.Add(-2*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}

	want := []string{"d-hot", "d-feat-low", "d-feat-none", "d-plain", "d-old"}
	for i, wantID := range want {
		id, ok, err := st.ArchiveNextDrama()
		if err != nil || !ok {
			t.Fatalf("pick %d: id=%q ok=%v err=%v", i, id, ok, err)
		}
		if id != wantID {
			t.Fatalf("pick %d = %q, want %q", i, id, wantID)
		}
		if err := st.ArchiveTouchDrama(id, now); err != nil {
			t.Fatal(err)
		}
	}
	// d-old's pending episode finishing leaves every drama terminal, so the sweep ends.
	if _, err := st.db.Exec(`UPDATE cold_archive SET status='done' WHERE episode_id='old-ep1'`); err != nil {
		t.Fatal(err)
	}
	if id, ok, err := st.ArchiveNextDrama(); ok || err != nil {
		t.Fatalf("after all swept: id=%q ok=%v err=%v, want no drama left", id, ok, err)
	}
}
