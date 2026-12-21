package main

import (
	"strings"
	"testing"
)

// TestHQAdminList drives the store list the /admin/hq page renders: filter by
// status, needs-attention ordering, and title/reason carried through.
func TestHQAdminList(t *testing.T) {
	st := openHQStore(t)
	for _, tc := range []struct{ id, title, status, reason string }{
		{"1000000000000000001", "Published drama", "published", ""},
		{"1000000000000000002", "Quarantined drama", "quarantined", "short side 360 below 720p"},
		{"1000000000000000003", "Ingested drama", "ingested", ""},
		{"1000000000000000004", "Scanning drama", "scanning", "ffprobe not available"},
	} {
		if _, err := st.CatalogPut(Drama{ID: tc.id, Title: tc.title, NumVideos: 1}, "theme:9", 0); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE drama_catalog SET hq_status=?, hq_reason=? WHERE id=?`, tc.status, tc.reason, tc.id); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := st.CatalogHQList("scanning", 100)
	if err != nil || len(rows) != 1 || rows[0].DramaID != "1000000000000000004" || rows[0].Title != "Scanning drama" || rows[0].Reason != "ffprobe not available" {
		t.Fatalf("scanning filter rows=%+v err=%v", rows, err)
	}
	rows, err = st.CatalogHQList("", 100)
	if err != nil || len(rows) != 4 {
		t.Fatalf("unfiltered rows=%+v err=%v", rows, err)
	}
	if rows[0].Status != HQScanning || rows[1].Status != HQIngested || rows[2].Status != HQQuarantined || rows[3].Status != HQPublished {
		t.Fatalf("needs-attention order wrong: %s %s %s %s", rows[0].Status, rows[1].Status, rows[2].Status, rows[3].Status)
	}
	if _, err := st.CatalogHQList("", 0); err != nil {
		t.Fatalf("limit 0 should clamp, not error: %v", err)
	}
}

// TestHQAdminPage renders /admin/hq for an admin: counts, filtered rows, and
// publish/quarantine buttons wired to the override API. A bad filter falls
// back to needs-attention instead of erroring.
func TestHQAdminPage(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	const id = "7715233405928641556"
	if _, err := env.st.CatalogPut(Drama{ID: id, Title: "HQ admin page drama", NumVideos: 1}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.db.Exec(`UPDATE drama_catalog SET hq_status='scanning', hq_reason='ffprobe not available' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	code, body := env.get(t, "/admin/hq?status=scanning")
	if code != 200 {
		t.Fatalf("/admin/hq status=%d", code)
	}
	for _, want := range []string{"HQ gate", "HQ admin page drama", "ffprobe not available", `data-hq-row="` + id + `"`, `data-hq-action="publish"`, `data-hq-action="quarantine"`, `src="/static/hq.js`} {
		if !strings.Contains(body, want) {
			t.Fatalf("/admin/hq missing %q", want)
		}
	}
	code, body = env.get(t, "/admin/hq?status=bogus")
	if code != 200 || !strings.Contains(body, "HQ admin page drama") {
		t.Fatalf("bad filter status=%d body has row=%v", code, strings.Contains(body, "HQ admin page drama"))
	}
	code, _ = env.get(t, "/admin/hq?status=published")
	if code != 200 {
		t.Fatalf("/admin/hq?status=published status=%d", code)
	}
}
