package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func openReviewStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenStore(t.TempDir() + "/reviews.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestReviewsStoreProfileScopeAndOnePerProfile(t *testing.T) {
	st := openReviewStore(t)
	u, _ := st.UpsertUser("user_rev")
	p1, _ := st.CreateProfile(u.ID, "Main")
	p2, _ := st.CreateProfile(u.ID, "Kids")
	drama := "7715233405928641556"

	if _, err := st.ReviewUpsert(p1.ID, drama, 4, "solid drama"); err != nil {
		t.Fatal(err)
	}
	// Same profile, same drama: replaces, stays one row, resets to pending.
	rev, err := st.ReviewUpsert(p1.ID, drama, 2, "changed my mind")
	if err != nil || rev.Rating != 2 || rev.Status != "pending" {
		t.Fatalf("upsert = %+v %v", rev, err)
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM reviews WHERE drama_id=?`, drama).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows for drama = %d %v, want 1", n, err)
	}
	// A second profile has its own review.
	if _, err := st.ReviewUpsert(p2.ID, drama, 5, "kids love it"); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM reviews WHERE drama_id=?`, drama).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows for drama = %d, want 2 (one per profile)", n)
	}
	// Another profile cannot see or delete the first profile's review.
	if _, found, _ := st.ReviewGet(p2.ID, "7720000000000000001"); found {
		t.Fatal("profile 2 review leaked into another drama")
	}
	if ok, _ := st.ReviewDelete(p2.ID, drama); !ok {
		t.Fatal("delete own review should succeed")
	}
	if _, found, _ := st.ReviewGet(p1.ID, drama); !found {
		t.Fatal("deleting profile 2 review removed profile 1's")
	}
}

func TestReviewsStoreValidationAndCap(t *testing.T) {
	st := openReviewStore(t)
	u, _ := st.UpsertUser("user_rev2")
	p, _ := st.CreateProfile(u.ID, "Main")
	for _, rating := range []int{0, 6, -1} {
		if _, err := st.ReviewUpsert(p.ID, "7715233405928641556", rating, ""); err == nil {
			t.Fatalf("rating %d accepted", rating)
		}
	}
	rev, err := st.ReviewUpsert(p.ID, "7715233405928641556", 5, strings.Repeat("x", 700))
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(rev.Body)) != maxReviewBodyLen {
		t.Fatalf("body cap = %d runes, want %d", len([]rune(rev.Body)), maxReviewBodyLen)
	}
}

func TestReviewsStorePendingNotPublicAndModeration(t *testing.T) {
	st := openReviewStore(t)
	u, _ := st.UpsertUser("user_rev3")
	p1, _ := st.CreateProfile(u.ID, "Main")
	p2, _ := st.CreateProfile(u.ID, "Second")
	drama := "7715233405928641556"
	if _, err := st.ReviewUpsert(p1.ID, drama, 5, "great"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewUpsert(p2.ID, drama, 1, "rough"); err != nil {
		t.Fatal(err)
	}
	// Pending reviews are not public and do not count.
	sum, err := st.ReviewSummary(drama)
	if err != nil || sum.Count != 0 || sum.Average != 0 {
		t.Fatalf("pending summary = %+v %v", sum, err)
	}
	if rows, total, _ := st.ReviewsApproved(drama, 20, 0); len(rows) != 0 || total != 0 {
		t.Fatalf("approved list = %d total %d, want empty", len(rows), total)
	}
	// Approve one: average reflects approved only.
	var id1 int64
	if err := st.db.QueryRow(`SELECT id FROM reviews WHERE profile_id=?`, p1.ID).Scan(&id1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.ReviewSetStatus(id1, "approved", "admin1"); !ok {
		t.Fatal("approve failed")
	}
	sum, _ = st.ReviewSummary(drama)
	if sum.Count != 1 || sum.Average != 5 {
		t.Fatalf("summary = %+v, want 5.0 x1", sum)
	}
	// Editing an approved review sends it back to pending and off the list.
	if _, err := st.ReviewUpsert(p1.ID, drama, 3, "revised"); err != nil {
		t.Fatal(err)
	}
	sum, _ = st.ReviewSummary(drama)
	if sum.Count != 0 {
		t.Fatalf("edited review still public: %+v", sum)
	}
	// Admin queue filters by status.
	if rows, _, _ := st.ReviewAdminList("pending", 50, 0); len(rows) != 2 {
		t.Fatalf("pending queue = %d, want 2", len(rows))
	}
	if rows, _, _ := st.ReviewAdminList("rejected", 50, 0); len(rows) != 0 {
		t.Fatalf("rejected queue = %d, want 0", len(rows))
	}
	if ok, err := st.ReviewSetStatus(id1, "approved", "admin1"); !ok || err != nil {
		t.Fatalf("re-approve = %v %v", ok, err)
	}
}

func TestReviewsHandlersProfileScoped(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	drama := "7715233405928641556"
	do := func(method, path, body string, hdr map[string]string) (int, map[string]any) {
		t.Helper()
		req := env.req(method, env.app.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		b, _ := io.ReadAll(resp.Body)
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, out
	}
	// Anonymous writes refused.
	resp, _ := http.Post(env.app.URL+"/api/dramas/"+drama+"/review", "application/json", strings.NewReader(`{"rating":5}`))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous review = %d, want 401", resp.StatusCode)
	}
	// Signed-in write lands pending and is not public yet.
	st, out := do(http.MethodPost, "/api/dramas/"+drama+"/review", `{"rating":5,"body":"great"}`, nil)
	if st != 200 {
		t.Fatalf("post review = %d %v", st, out)
	}
	if list := env.getJSON(t, "/api/dramas/"+drama+"/reviews"); list["count"] != float64(0) {
		t.Fatalf("pending counted publicly: %v", list)
	}
	// My review reads back for the same profile.
	if mine := env.getJSON(t, "/api/dramas/"+drama+"/review"); mine["review"] == nil {
		t.Fatalf("my review missing: %v", mine)
	}
	// A second profile of the same user writes independently and cannot
	// overwrite the first profile's review.
	u, _, _ := env.st.UserByClerkID("user_test")
	kids, _ := env.st.CreateProfile(u.ID, "Kids")
	hdr := map[string]string{"X-Profile-Id": strconv.FormatInt(kids.ID, 10)}
	st, _ = do(http.MethodPost, "/api/dramas/"+drama+"/review", `{"rating":1,"body":"kids say no"}`, hdr)
	if st != 200 {
		t.Fatalf("kids review = %d", st)
	}
	if got := env.getJSON(t, "/api/dramas/"+drama+"/review"); got["review"].(map[string]any)["rating"] != float64(5) {
		t.Fatalf("first profile rating changed by kids: %v", got)
	} else {
		for _, leaked := range []string{"moderated_by", "profile_id"} {
			if _, present := got["review"].(map[string]any)[leaked]; present {
				t.Fatalf("owner review leaks %s: %v", leaked, got)
			}
		}
	}
	// Invalid rating refused.
	if st, _ := do(http.MethodPost, "/api/dramas/"+drama+"/review", `{"rating":9}`, nil); st != http.StatusBadRequest {
		t.Fatalf("rating 9 = %d, want 400", st)
	}
	// Delete is per profile.
	if st, _ := do(http.MethodDelete, "/api/dramas/"+drama+"/review", "", hdr); st != 200 {
		t.Fatalf("delete = %d", st)
	}
	if mine := env.getJSON(t, "/api/dramas/"+drama+"/review"); mine["review"] == nil {
		t.Fatal("first profile review gone after kids delete")
	}
}

func TestReviewsAdminGateAndQueue(t *testing.T) {
	t.Setenv("TOKLIB_ADMIN_USER_IDS", "user_test")
	env := newSignedInStage2TestEnv(t, "active")
	drama := "7715233405928641556"
	// Seed a pending review directly.
	if _, err := env.st.ReviewUpsert(env.profileID, drama, 4, "needs eyes"); err != nil {
		t.Fatal(err)
	}
	// Forwarded (tunnel) without a session goes to the admin sign-in, not the queue.
	{
		req, _ := http.NewRequest(http.MethodGet, env.app.URL+"/admin/reviews", nil)
		req.Header.Set("CF-Connecting-IP", "203.0.113.9")
		client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/admin/login" {
			t.Fatalf("forwarded anon queue = %d %s, want redirect to /admin/login", resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	// Signed-in admin (env cookie, user_test) sees the queue.
	st, body := env.get(t, "/admin/reviews")
	if st != 200 || !strings.Contains(body, "needs eyes") || !strings.Contains(body, "4/5") {
		t.Fatalf("admin queue = %d, contains review: %v", st, strings.Contains(body, "needs eyes"))
	}
	// Moderate it approved via the form, then the public average moves.
	var rid int64
	if err := env.st.db.QueryRow(`SELECT id FROM reviews WHERE drama_id=?`, drama).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	resp, err := http.PostForm(env.app.URL+"/admin/reviews/moderate", url.Values{"id": {strconv.FormatInt(rid, 10)}, "status": {"approved"}, "filter": {"pending"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("moderate redirect follow = %d", resp.StatusCode)
	}
	if list := env.getJSON(t, "/api/dramas/"+drama+"/reviews"); list["count"] != float64(1) || list["average"] != float64(4) {
		t.Fatalf("public after approve = %v, want average 4 count 1", list)
	} else if revs, ok := list["reviews"].([]any); !ok || len(revs) != 1 {
		t.Fatalf("public reviews shape = %v", list["reviews"])
	} else if rev, ok := revs[0].(map[string]any); !ok {
		t.Fatalf("public review shape = %v", revs[0])
	} else {
		for _, leaked := range []string{"moderated_by", "profile_id", "status"} {
			if _, present := rev[leaked]; present {
				t.Fatalf("public review leaks %s: %v", leaked, rev)
			}
		}
	}
	if st, body := env.get(t, "/admin/reviews?status=approved"); st != 200 || !strings.Contains(body, "needs eyes") {
		t.Fatalf("approved filter = %d", st)
	}
	// Bad drama id still answers a stable empty summary.
	if list := env.getJSON(t, "/api/dramas/abc/reviews"); list["count"] != float64(0) {
		t.Fatalf("bad id list = %v", list)
	}
}

func TestDramaPageShowsReviewForm(t *testing.T) {
	env := newSignedInStage2TestEnv(t, "active")
	st, body := env.get(t, "/drama/7715233405928641556")
	if st != 200 || !strings.Contains(body, `id="reviewForm"`) || !strings.Contains(body, "Ratings and reviews") {
		t.Fatalf("drama page status=%d review form: %v", st, strings.Contains(body, `id="reviewForm"`))
	}
}
