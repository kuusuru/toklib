package main

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// signedInSocialEnv is the ordinary signed-in env with one profile named "Me", the
// default every new account gets.
func signedInSocialEnv(t *testing.T) *stage2TestEnv {
	t.Helper()
	env := newSignedInStage2TestEnv(t, "active")
	return env
}

// TestProfileRename: the default profile can be renamed, only by its owner.
func TestProfileRename(t *testing.T) {
	env := signedInSocialEnv(t)

	out := env.postJSON(t, "/api/profiles/rename", map[string]any{"id": env.profileID, "name": "Mikaeel"})
	prof, _ := out["profile"].(map[string]any)
	if prof == nil || prof["name"] != "Mikaeel" {
		t.Fatalf("rename response=%v", out)
	}
	list := env.getJSON(t, "/api/profiles")
	profs, _ := list["profiles"].([]any)
	if len(profs) != 1 || profs[0].(map[string]any)["name"] != "Mikaeel" {
		t.Fatalf("profiles after rename=%v", list["profiles"])
	}

	// A profile that belongs to someone else is not found, and empty names are refused.
	other := testProfile(t, env.st, "user_other")
	if out := env.postJSON(t, "/api/profiles/rename", map[string]any{"id": other, "name": "Hijack"}); out["error"] == nil {
		t.Fatalf("renaming another user's profile succeeded: %v", out)
	}
	if out := env.postJSON(t, "/api/profiles/rename", map[string]any{"id": env.profileID, "name": "   "}); out["error"] == nil {
		t.Fatalf("empty name accepted: %v", out)
	}
}

// TestLikesPerProfile: one like per profile, a shared count, and no likes for anonymous.
func TestLikesPerProfile(t *testing.T) {
	env := signedInSocialEnv(t)
	const drama = "7715233405928641556"

	out := env.postJSON(t, "/api/like", map[string]any{"drama_id": drama})
	if out["liked"] != true || out["likes"].(float64) != 1 {
		t.Fatalf("first like=%v", out)
	}
	// A second profile likes the same drama: the count is shared, the state is per profile.
	second := testProfile(t, env.st, "user_second")
	if _, _, err := env.st.LikeToggle(second, drama); err != nil {
		t.Fatal(err)
	}
	if n, _ := env.st.LikeCount(drama); n != 2 {
		t.Fatalf("count=%d, want 2", n)
	}
	out = env.postJSON(t, "/api/like", map[string]any{"drama_id": drama})
	if out["liked"] != false || out["likes"].(float64) != 1 {
		t.Fatalf("unlike=%v", out)
	}
	if likes := env.getJSON(t, "/api/likes"); len(likes["items"].([]any)) != 0 {
		t.Fatalf("likes after unlike=%v", likes)
	}
	// Bad id and anonymous.
	if out := env.postJSON(t, "/api/like", map[string]any{"drama_id": "not an id"}); out["error"] == nil {
		t.Fatalf("bad drama id accepted: %v", out)
	}
	anon, err := http.Post(env.app.URL+"/api/like", "application/json", strings.NewReader(`{"drama_id":"`+drama+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	anon.Body.Close()
	if anon.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous like=%d, want 401", anon.StatusCode)
	}
}

// TestPlaylistsLifecycle: create, rename, add, de-duplicate, remove, delete.
func TestPlaylistsLifecycle(t *testing.T) {
	env := signedInSocialEnv(t)
	const drama = "7715233405928641556"

	out := env.postJSON(t, "/api/lists", map[string]any{"name": "Weekend"})
	list, _ := out["list"].(map[string]any)
	if list == nil {
		t.Fatalf("create list=%v", out)
	}
	id := int64(list["id"].(float64))
	if lists := env.getJSON(t, "/api/lists"); len(lists["lists"].([]any)) != 1 {
		t.Fatalf("lists=%v", lists)
	}
	if out := env.postJSON(t, "/api/lists", map[string]any{"name": "   "}); out["error"] == nil {
		t.Fatalf("empty list name accepted: %v", out)
	}

	if out := env.postJSON(t, "/api/lists/"+itoa(id), map[string]any{"name": "Rainy weekend"}); out["name"] != "Rainy weekend" {
		t.Fatalf("rename=%v", out)
	}
	if out := env.postJSON(t, "/api/lists/"+itoa(id)+"/items", map[string]any{"drama_id": drama}); out["added"] != true {
		t.Fatalf("add item=%v", out)
	}
	if out := env.postJSON(t, "/api/lists/"+itoa(id)+"/items", map[string]any{"drama_id": drama}); out["added"] != false {
		t.Fatalf("duplicate add=%v", out)
	}
	items := env.getJSON(t, "/api/lists/"+itoa(id))
	if got := items["items"].([]any); len(got) != 1 || got[0] != drama {
		t.Fatalf("items=%v", items)
	}
	if out := env.postJSON(t, "/api/lists/"+itoa(id)+"/items", map[string]any{"drama_id": "bogus"}); out["error"] == nil {
		t.Fatalf("bad drama id accepted: %v", out)
	}

	req := env.req(http.MethodDelete, env.app.URL+"/api/lists/"+itoa(id)+"/items/"+drama, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove item=%d", resp.StatusCode)
	}
	if items := env.getJSON(t, "/api/lists/"+itoa(id)); len(items["items"].([]any)) != 0 {
		t.Fatalf("items after remove=%v", items)
	}

	req = env.req(http.MethodDelete, env.app.URL+"/api/lists/"+itoa(id), nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete list=%d", resp.StatusCode)
	}
	if lists := env.getJSON(t, "/api/lists"); len(lists["lists"].([]any)) != 0 {
		t.Fatalf("lists after delete=%v", lists)
	}
}

// TestPlaylistIsolationAndCap: another profile cannot touch my list, and the cap holds.
func TestPlaylistIsolationAndCap(t *testing.T) {
	env := signedInSocialEnv(t)
	list, ok, err := env.st.CreatePlaylist(env.profileID, "Mine")
	if err != nil || !ok {
		t.Fatalf("create: %v %v", ok, err)
	}
	other := testProfile(t, env.st, "user_other")
	if _, ok, err := env.st.AddPlaylistItem(other, list.ID, "7715233405928641556"); err != nil || ok {
		t.Fatalf("another profile added to my list: ok=%v err=%v", ok, err)
	}
	if _, _, ok, _ := env.st.PlaylistItems(other, list.ID); ok {
		t.Fatal("another profile read my list")
	}
	if ok, _ := env.st.DeletePlaylist(other, list.ID); ok {
		t.Fatal("another profile deleted my list")
	}
	for i := 0; i < maxPlaylistsPerProfile-1; i++ {
		if _, ok, err := env.st.CreatePlaylist(env.profileID, "List "+itoa(int64(i))); err != nil || !ok {
			t.Fatalf("create %d: ok=%v err=%v", i, ok, err)
		}
	}
	if _, ok, _ := env.st.CreatePlaylist(env.profileID, "One too many"); ok {
		t.Fatal("the per-profile list cap was not enforced")
	}
}

// TestHistoryGroupsByDrama: the grid data is one entry per drama, newest first, with its
// episode count, not one entry per saved position.
func TestHistoryGroupsByDrama(t *testing.T) {
	env := signedInSocialEnv(t)
	seriesA, seriesB := dramaSeriesID("7715233405928641556"), dramaSeriesID("7716799289175790593")
	rows := []Progress{
		{VideoID: "7000000000000000001", SeriesID: seriesA, Caption: "A ep 1", Cover: "/s/c/1", Part: 1, PositionMs: 1000, DurationMs: 2000},
		{VideoID: "7000000000000000002", SeriesID: seriesA, Caption: "A ep 2", Cover: "/s/c/2", Part: 2, PositionMs: 1900, DurationMs: 2000},
		{VideoID: "7000000000000000003", SeriesID: seriesB, Caption: "B ep 1", Cover: "/s/c/3", Part: 1, PositionMs: 500, DurationMs: 2000},
	}
	for _, p := range rows {
		if err := env.st.ProgressPut(p, env.profileID); err != nil {
			t.Fatal(err)
		}
	}
	hist := env.getJSON(t, "/api/history")
	items, _ := hist["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("history=%v, want 2 dramas", hist)
	}
	first := items[0].(map[string]any)
	if first["series_id"] != seriesB {
		t.Fatalf("first entry=%v, want the most recently watched drama %s", first, seriesB)
	}
	second := items[1].(map[string]any)
	if second["series_id"] != seriesA || second["episodes"].(float64) != 2 {
		t.Fatalf("second entry=%v, want drama A with 2 episodes", second)
	}
	if second["finished"] != true {
		t.Fatalf("second entry=%v, want finished at 95%%", second)
	}
}

func TestSignedInBodyAttribute(t *testing.T) {
	anon := newStage2TestEnv(t, "active")
	putDrama(t, anon.st, Drama{ID: "7715233405928641556", Title: "Gate Drama"}, "theme:1", 0)
	for _, path := range []string{"/drama/7715233405928641556", "/mylist"} {
		status, body := anon.get(t, path)
		if status != http.StatusOK || !strings.Contains(body, `data-signed-in="0"`) {
			t.Fatalf("anon %s status=%d missing data-signed-in=\"0\"", path, status)
		}
	}
	signed := newStage2TestEnv(t, "active")
	signed.signInProfile(t)
	putDrama(t, signed.st, Drama{ID: "7715233405928641556", Title: "Gate Drama"}, "theme:1", 0)
	for _, path := range []string{"/drama/7715233405928641556", "/mylist"} {
		status, body := signed.get(t, path)
		if status != http.StatusOK || !strings.Contains(body, `data-signed-in="1"`) {
			t.Fatalf("signed-in %s status=%d missing data-signed-in=\"1\"", path, status)
		}
	}
}

func itoa(n int64) string {
	return strconv.FormatInt(n, 10)
}
