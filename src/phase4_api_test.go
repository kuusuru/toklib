package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Phase 4 API additions: profile delete, history management, likes list and the
// discover sort. Each is owner-scoped and validated on the server.

func TestAPIProfileDelete(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	u, err := env.st.UpsertUser("user_test")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Second", false, maxProfilesPerUser)
	if err != nil {
		t.Fatal(err)
	}
	post := func(body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		resp, raw := doWithCookies(t, http.MethodPost, env.app.URL+"/api/profiles/delete", []*http.Cookie{env.cookie}, b, nil)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	if code, _ := post(map[string]any{"id": second.ID}); code != http.StatusBadRequest {
		t.Fatalf("delete without confirm = %d, want 400", code)
	}
	if code, _ := post(map[string]any{"id": env.profileID, "confirm": true}); code != http.StatusConflict {
		t.Fatalf("delete active profile = %d, want 409", code)
	}
	if code, out := post(map[string]any{"id": second.ID, "confirm": true}); code != http.StatusOK || out["deleted"] != true {
		t.Fatalf("delete second = %d %v", code, out)
	}
	if _, ok, _ := env.st.ProfileForUser(u.ID, second.ID); ok {
		t.Fatal("profile still exists after delete")
	}
	// The store refuses the last profile even when the handler is bypassed.
	if done, err := env.st.DeleteProfile(u.ID, env.profileID); err != nil || done {
		t.Fatalf("last profile delete = %v %v, want refused", done, err)
	}
	if !hasAuditAction(t, env.st, "profile.delete") {
		t.Fatal("no audit row for profile delete")
	}
}

func TestAPIHistoryManagement(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	u, _ := env.st.UpsertUser("user_test")
	other, _, err := env.st.CreateProfileWithKidsIfUnderCap(u.ID, "Other", false, maxProfilesPerUser)
	if err != nil {
		t.Fatal(err)
	}
	vid1, vid2 := fakeEpisodeID(1), fakeEpisodeID(2)
	for _, id := range []string{vid1, vid2} {
		if err := env.st.ProgressPut(Progress{VideoID: id, Caption: "Episode", PositionMs: 1000, DurationMs: 60000}, env.profileID); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.st.ProgressPut(Progress{VideoID: vid1, Caption: "Other", PositionMs: 1000, DurationMs: 60000}, other.ID); err != nil {
		t.Fatal(err)
	}
	resp, body := doWithCookies(t, http.MethodGet, env.app.URL+"/api/history", []*http.Cookie{env.cookie}, nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), vid1) {
		t.Fatalf("history list = %d %s", resp.StatusCode, body)
	}
	resp, raw := doWithCookies(t, http.MethodDelete, env.app.URL+"/api/history/"+vid1, []*http.Cookie{env.cookie}, nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"deleted":true`) {
		t.Fatalf("delete one = %d %s", resp.StatusCode, raw)
	}
	if _, ok, _ := env.st.ProgressGet(vid1, env.profileID); ok {
		t.Fatal("history row still exists")
	}
	if _, ok, _ := env.st.ProgressGet(vid2, env.profileID); !ok {
		t.Fatal("deleting one row removed another")
	}
	resp, raw = doWithCookies(t, http.MethodDelete, env.app.URL+"/api/history", []*http.Cookie{env.cookie}, nil, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"cleared":1`) {
		t.Fatalf("clear all = %d %s", resp.StatusCode, raw)
	}
	if rows, _ := env.st.ProgressList(10, env.profileID); len(rows) != 0 {
		t.Fatalf("history after clear = %d rows", len(rows))
	}
	// Clearing one profile never touches another profile's history.
	if _, ok, _ := env.st.ProgressGet(vid1, other.ID); !ok {
		t.Fatal("clear removed another profile's history")
	}
	// Anonymous callers are refused.
	if resp, _ := doWithCookies(t, http.MethodDelete, env.app.URL+"/api/history", nil, nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous clear = %d, want 401", resp.StatusCode)
	}
}

func TestAPILikesListCarriesDramaCards(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	dramaID := "7719000000000000777"
	if _, err := env.st.catalogPutPublished(Drama{ID: dramaID, Title: "The Liked Drama", NumVideos: 12}, "test", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.st.LikeToggle(env.profileID, dramaID); err != nil {
		t.Fatal(err)
	}
	resp, raw := doWithCookies(t, http.MethodGet, env.app.URL+"/api/likes", []*http.Cookie{env.cookie}, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/likes = %d", resp.StatusCode)
	}
	var out struct {
		Items  []string `json:"items"`
		Dramas []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Cover string `json:"cover"`
			Href  string `json:"href"`
		} `json:"dramas"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 || out.Items[0] != dramaID {
		t.Fatalf("items = %v, original shape changed", out.Items)
	}
	if len(out.Dramas) != 1 || out.Dramas[0].ID != dramaID || out.Dramas[0].Title == "" || out.Dramas[0].Href != "/drama/"+dramaID || out.Dramas[0].Cover == "" {
		t.Fatalf("dramas = %+v", out.Dramas)
	}
}

func TestCatalogSortAllowList(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	for i, d := range []Drama{
		{ID: "7719000000000000101", Title: "Few Views", Views: 10, NumVideos: 3},
		{ID: "7719000000000000102", Title: "Most Views", Views: 90, NumVideos: 1},
		{ID: "7719000000000000103", Title: "Middle Views", Views: 50, NumVideos: 2},
	} {
		if _, err := env.st.catalogPutPublished(d, "test", i); err != nil {
			t.Fatal(err)
		}
	}
	read := func(sort string) (string, []string) {
		_, raw := doWithCookies(t, http.MethodGet, env.app.URL+"/api/catalog?sort="+url.QueryEscape(sort), nil, nil, nil)
		var out struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			Sort string `json:"sort"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(out.Items))
		for _, it := range out.Items {
			ids = append(ids, it.ID)
		}
		return out.Sort, ids
	}
	if sort, ids := read("views"); sort != "views" || strings.Join(ids, ",") != "7719000000000000102,7719000000000000103,7719000000000000101" {
		t.Fatalf("views order = %s %v", sort, ids)
	}
	if sort, ids := read("episodes"); sort != "episodes" || strings.Join(ids, ",") != "7719000000000000101,7719000000000000103,7719000000000000102" {
		t.Fatalf("episodes order = %s %v", sort, ids)
	}
	// Raw SQL is never accepted: an unknown sort falls back to views.
	if sort, ids := read("views; DROP TABLE drama_catalog"); sort != "views" || len(ids) != 3 {
		t.Fatalf("injection sort = %s %v", sort, ids)
	}
}
