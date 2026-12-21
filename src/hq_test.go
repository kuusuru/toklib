package main

import (
	"context"
	"net/http"
	"testing"
)

// catalogPutPublished is CatalogPut plus an immediate publish. Most existing tests care
// about catalog content, not the HQ gate, so they use this to keep a row visible on the
// hub exactly as before the gate existed. The gate itself is tested below.
func (s *Store) catalogPutPublished(d Drama, source string, rank int) (bool, error) {
	inserted, err := s.CatalogPut(d, source, rank)
	if err != nil {
		return inserted, err
	}
	if _, _, err := s.CatalogHQOverride(d.ID, "publish", "test fixture"); err != nil {
		return inserted, err
	}
	return inserted, nil
}

func openHQStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenStore(t.TempDir() + "/hq.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// TestHQStatusMachine pins every allowed and refused transition of
// ingested -> scanning -> published | quarantined, plus the two end states being terminal
// for the scanner (only an override leaves them).
func TestHQStatusMachine(t *testing.T) {
	allowed := map[[2]HQStatus]bool{
		{HQIngested, HQScanning}:     true,
		{HQScanning, HQPublished}:    true,
		{HQScanning, HQQuarantined}:  true,
		{HQIngested, HQPublished}:    false,
		{HQIngested, HQQuarantined}:  false,
		{HQPublished, HQScanning}:    false,
		{HQQuarantined, HQScanning}:  false,
		{HQPublished, HQQuarantined}: false,
		{HQQuarantined, HQPublished}: false,
		{HQScanning, HQScanning}:     false,
	}
	for pair, want := range allowed {
		if got := hqCanTransition(pair[0], pair[1]); got != want {
			t.Fatalf("%s -> %s = %v, want %v", pair[0], pair[1], got, want)
		}
	}
	for _, st := range hqAllStatuses {
		if !hqValidStatus(st) {
			t.Fatalf("%s is not valid", st)
		}
	}
	if hqValidStatus("bogus") {
		t.Fatal("bogus accepted as a status")
	}
}

// TestHQEvaluateThresholds covers each rule: vertical, 720p short side, audio, duration and
// the bitrate floor, and that an unknown bitrate is not a failure.
func TestHQEvaluateThresholds(t *testing.T) {
	good := MediaProbe{Width: 720, Height: 1280, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}
	if v := hqEvaluate(good); !v.Pass {
		t.Fatalf("good probe failed: %v", v.Reasons)
	}
	cases := []struct {
		name string
		p    MediaProbe
	}{
		{"landscape", MediaProbe{Width: 1280, Height: 720, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}},
		{"low resolution", MediaProbe{Width: 540, Height: 960, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}},
		{"no audio", MediaProbe{Width: 720, Height: 1280, DurationMs: 60_000, Bitrate: 1_200_000}},
		{"low bitrate", MediaProbe{Width: 720, Height: 1280, DurationMs: 60_000, Bitrate: 120_000, HasAudio: true}},
		{"stub clip", MediaProbe{Width: 720, Height: 1280, DurationMs: 500, Bitrate: 1_200_000, HasAudio: true}},
		{"no dimensions", MediaProbe{HasAudio: true}},
	}
	for _, c := range cases {
		if v := hqEvaluate(c.p); v.Pass {
			t.Fatalf("%s passed: %+v", c.name, c.p)
		}
	}
	// 720 on the short side is in, not just above it, and an unknown bitrate is a note.
	if v := hqEvaluate(MediaProbe{Width: 720, Height: 1280, DurationMs: 60_000, HasAudio: true}); !v.Pass {
		t.Fatalf("720p without a bitrate failed: %v", v.Reasons)
	}
	if v := hqEvaluate(MediaProbe{Width: 1080, Height: 1920, DurationMs: 60_000, Bitrate: 3_000_000, HasAudio: true}); !v.Pass {
		t.Fatalf("1080p failed: %v", v.Reasons)
	}
}

// TestHQAggregate: one bad episode quarantines the drama, and no probe is not a pass.
func TestHQAggregate(t *testing.T) {
	good := MediaProbe{Width: 720, Height: 1280, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}
	bad := MediaProbe{Width: 1280, Height: 720, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}
	if v := hqAggregate(nil); v.Pass {
		t.Fatal("no probes passed")
	}
	if v := hqAggregate([]MediaProbe{good, good}); !v.Pass {
		t.Fatalf("two good probes failed: %v", v.Reasons)
	}
	if v := hqAggregate([]MediaProbe{good, bad}); v.Pass || len(v.Reasons) == 0 {
		t.Fatalf("a mixed set passed: %+v", v)
	}
}

// TestParseFFProbeJSON reads the real ffprobe shape (numbers as strings) and derives the
// bitrate from size and duration when format bit_rate is absent.
func TestParseFFProbeJSON(t *testing.T) {
	raw := []byte(`{"streams":[
		{"codec_type":"video","codec_name":"h264","width":720,"height":1280},
		{"codec_type":"audio","codec_name":"aac"}],
		"format":{"duration":"12.500000","bit_rate":"900000","size":"1406250"}}`)
	p, err := parseFFProbeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != 720 || p.Height != 1280 || !p.HasAudio || p.VideoCodec != "h264" || p.AudioCodec != "aac" {
		t.Fatalf("parsed %+v", p)
	}
	if p.DurationMs != 12500 || p.Bitrate != 900000 {
		t.Fatalf("duration/bitrate %+v", p)
	}
	noBitrate := []byte(`{"streams":[{"codec_type":"video","width":1080,"height":1920}],"format":{"duration":"10","size":"1250000"}}`)
	p, err = parseFFProbeJSON(noBitrate)
	if err != nil {
		t.Fatal(err)
	}
	if p.Bitrate != 1_000_000 {
		t.Fatalf("derived bitrate = %d, want 1000000", p.Bitrate)
	}
	if _, err := parseFFProbeJSON([]byte("not json")); err == nil {
		t.Fatal("bad json accepted")
	}
}

// TestHQMissingFFprobeKeepsScanning is the graceful-degradation rule: with no ffprobe the
// row stays in scanning with a reason, the process does not crash, and nothing is
// quarantined by mistake.
func TestHQMissingFFprobeKeepsScanning(t *testing.T) {
	st := openHQStore(t)
	const id = "7715233405928641556"
	if _, err := st.CatalogPut(Drama{ID: id, Title: "No ffprobe drama", NumVideos: 2}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	oldLook := hqLookPath
	hqLookPath = func(string) (string, error) { return "", errHQProbeUnavailable }
	defer func() { hqLookPath = oldLook }()

	svc := &Service{cfg: &Config{}, st: st}
	claimed, err := st.CatalogHQClaim(5, 0)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim=%v err=%v", claimed, err)
	}
	status, err := svc.hqDecide(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if status != HQScanning {
		t.Fatalf("status=%s, want scanning", status)
	}
	got, _, err := st.CatalogHQGet(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != HQScanning || got.Reason != "ffprobe not available" {
		t.Fatalf("state=%+v", got)
	}
}

// TestHQStoreTransitions: the store enforces the machine, and an override is terminal for
// the scanner.
func TestHQStoreTransitions(t *testing.T) {
	st := openHQStore(t)
	const id = "7715233405928641556"
	if _, err := st.CatalogPut(Drama{ID: id, Title: "Gate drama", NumVideos: 3}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	state, ok, err := st.CatalogHQGet(id)
	if err != nil || !ok || state.Status != HQIngested {
		t.Fatalf("new row state=%+v ok=%v err=%v", state, ok, err)
	}
	// Directly ingested -> published is refused.
	if changed, err := st.CatalogHQSet(id, HQPublished, "skip"); err != nil || changed {
		t.Fatalf("ingested -> published changed=%v err=%v", changed, err)
	}
	if changed, err := st.CatalogHQSet(id, HQScanning, "scan"); err != nil || !changed {
		t.Fatalf("ingested -> scanning changed=%v err=%v", changed, err)
	}
	if changed, err := st.CatalogHQSet(id, HQQuarantined, "not vertical"); err != nil || !changed {
		t.Fatalf("scanning -> quarantined changed=%v err=%v", changed, err)
	}
	// Terminal for the scanner.
	if changed, err := st.CatalogHQSet(id, HQPublished, "retry"); err != nil || changed {
		t.Fatalf("quarantined -> published changed=%v err=%v", changed, err)
	}
	// The admin can move it, and the scanner then leaves it alone.
	if _, ok, err := st.CatalogHQOverride(id, "publish", "checked by hand"); err != nil || !ok {
		t.Fatalf("override publish ok=%v err=%v", ok, err)
	}
	if changed, err := st.CatalogHQSet(id, HQScanning, "rescan"); err != nil || changed {
		t.Fatalf("scan after override changed=%v err=%v", changed, err)
	}
	state, _, _ = st.CatalogHQGet(id)
	if state.Status != HQPublished || state.Override != "publish" {
		t.Fatalf("state after override=%+v", state)
	}
	if _, ok, _ := st.CatalogHQOverride(id, "explode", ""); ok {
		t.Fatal("unknown override accepted")
	}
	if _, ok, _ := st.CatalogHQOverride("9999999999999999999", "publish", ""); ok {
		t.Fatal("override on a missing drama accepted")
	}
}

// TestHubListsPublishedOnly: the shelves, pages and search show published rows only,
// while a direct catalog read still finds a quarantined one for the admin and the gate.
func TestHubListsPublishedOnly(t *testing.T) {
	st := openHQStore(t)
	put := func(id string, rank int) {
		t.Helper()
		if _, err := st.CatalogPut(Drama{ID: id, Title: "Drama " + id, NumVideos: 3, Views: int64(rank * 10)}, "theme:9", rank); err != nil {
			t.Fatal(err)
		}
	}
	const pub, quar, ing = "7715233405928641556", "7716799289175790593", "7717000000000000001"
	put(pub, 3)
	put(quar, 2)
	put(ing, 1)
	if _, ok, err := st.CatalogHQOverride(pub, "publish", "ok"); err != nil || !ok {
		t.Fatalf("publish=%v %v", ok, err)
	}
	if _, ok, err := st.CatalogHQOverride(quar, "quarantine", "landscape"); err != nil || !ok {
		t.Fatalf("quarantine=%v %v", ok, err)
	}

	ids := func(rows []CatalogRow, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	sample := ids(st.CatalogSample(400))
	if len(sample) != 1 || sample[0] != pub {
		t.Fatalf("CatalogSample=%v, want only %s", sample, pub)
	}
	if page := ids(st.CatalogPage(0, 24)); len(page) != 1 || page[0] != pub {
		t.Fatalf("CatalogPage=%v", page)
	}
	rows, total, err := st.CatalogSearch("drama", 0, 12)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != pub {
		t.Fatalf("CatalogSearch total=%d rows=%v", total, rows)
	}
	if got, ok, _ := st.CatalogGet(quar); !ok || got.ID != quar {
		t.Fatalf("direct read of a quarantined drama: ok=%v row=%v", ok, got.ID)
	}
	counts, err := st.CatalogHQCounts()
	if err != nil {
		t.Fatal(err)
	}
	if counts["published"] != 1 || counts["quarantined"] != 1 || counts["ingested"] != 1 {
		t.Fatalf("counts=%v", counts)
	}
}

// TestLegacyCatalogRowsStayPublished: rows that existed before migration 0004 keep the
// column default, so a deploy never empties the hub. A new row starts hidden.
func TestLegacyCatalogRowsStayPublished(t *testing.T) {
	st := openHQStore(t)
	if _, err := st.db.Exec(`INSERT INTO drama_catalog(id,title,data,sources,rank,views,first_seen,last_seen,updated_at) VALUES('7715233405928641556','Legacy','{}','theme:9',0,1,1,1,1)`); err != nil {
		t.Fatal(err)
	}
	state, ok, err := st.CatalogHQGet("7715233405928641556")
	if err != nil || !ok || state.Status != HQPublished {
		t.Fatalf("legacy row state=%+v ok=%v err=%v", state, ok, err)
	}
	if _, err := st.CatalogPut(Drama{ID: "7716799289175790593", Title: "New"}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := st.CatalogHQGet("7716799289175790593"); state.Status != HQIngested {
		t.Fatalf("new row state=%+v, want ingested", state)
	}
}

// TestAdminHQOverrideAPI drives the admin endpoints like a client: override, then status.
func TestAdminHQOverrideAPI(t *testing.T) {
	env := newStage2TestEnv(t, "active")
	const id = "7715233405928641556"
	if _, err := env.st.CatalogPut(Drama{ID: id, Title: "Admin gate drama", NumVideos: 2}, "theme:9", 0); err != nil {
		t.Fatal(err)
	}
	out := env.postJSON(t, "/api/admin/hq/override", map[string]any{"drama_id": id, "action": "publish", "reason": "checked"})
	state, _ := out["state"].(map[string]any)
	if state == nil || state["status"] != "published" || state["override"] != "publish" {
		t.Fatalf("override response=%v", out)
	}
	status := env.getJSON(t, "/api/admin/hq/status")
	counts, _ := status["counts"].(map[string]any)
	if counts == nil || counts["published"].(float64) != 1 {
		t.Fatalf("status=%v", status)
	}
	if out := env.postJSON(t, "/api/admin/hq/override", map[string]any{"drama_id": id, "action": "explode"}); out["error"] == nil {
		t.Fatalf("bad action accepted: %v", out)
	}
	if out := env.postJSON(t, "/api/admin/hq/override", map[string]any{"drama_id": "9999999999999999999", "action": "publish"}); out["error"] == nil {
		t.Fatalf("missing drama accepted: %v", out)
	}
	// Through the tunnel, without the admin token, the API is closed.
	req, err := http.NewRequest(http.MethodPost, env.app.URL+"/api/admin/hq/override", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("admin HQ override was open through the tunnel")
	}
}

// TestHQDecidePublishesAndQuarantines drives the decision with a fake prober: a passing
// probe publishes, a failing one quarantines with the reasons, and an unreachable probe
// leaves the row in scanning instead of blaming the media.
func TestHQDecidePublishesAndQuarantines(t *testing.T) {
	st := openHQStore(t)
	oldGate, oldProbe := hqGateEnabled, hqProbeDramaFn
	hqGateEnabled = true
	defer func() { hqGateEnabled, hqProbeDramaFn = oldGate, oldProbe }()

	seed := func(id string) {
		t.Helper()
		if _, err := st.CatalogPut(Drama{ID: id, Title: "Gate " + id, NumVideos: 2}, "theme:9", 0); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CatalogHQClaim(1, 0); err != nil {
			t.Fatal(err)
		}
	}
	svc := &Service{cfg: &Config{}, st: st}
	good := MediaProbe{Width: 720, Height: 1280, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}

	const pub, quar, unreachable = "7715233405928641556", "7716799289175790593", "7717000000000000001"
	seed(pub)
	hqProbeDramaFn = func(*Service, context.Context, string) ([]MediaProbe, error) { return []MediaProbe{good}, nil }
	if status, err := svc.hqDecide(context.Background(), pub); err != nil || status != HQPublished {
		t.Fatalf("publish status=%s err=%v", status, err)
	}

	seed(quar)
	hqProbeDramaFn = func(*Service, context.Context, string) ([]MediaProbe, error) {
		return []MediaProbe{{Width: 1280, Height: 720, DurationMs: 60_000, Bitrate: 1_200_000, HasAudio: true}}, nil
	}
	if status, err := svc.hqDecide(context.Background(), quar); err != nil || status != HQQuarantined {
		t.Fatalf("quarantine status=%s err=%v", status, err)
	}
	if state, _, _ := st.CatalogHQGet(quar); state.Status != HQQuarantined || state.Reason == "" {
		t.Fatalf("quarantined state=%+v", state)
	}

	seed(unreachable)
	hqProbeDramaFn = func(*Service, context.Context, string) ([]MediaProbe, error) {
		return nil, context.DeadlineExceeded
	}
	if status, _ := svc.hqDecide(context.Background(), unreachable); status != HQScanning {
		t.Fatalf("unreachable status=%s, want scanning", status)
	}

	// One scan pass reports what it decided. The pending row is retried once its
	// backoff has elapsed.
	if _, err := st.db.Exec(`UPDATE drama_catalog SET hq_checked_at=0 WHERE id=?`, unreachable); err != nil {
		t.Fatal(err)
	}
	hqProbeDramaFn = func(*Service, context.Context, string) ([]MediaProbe, error) { return []MediaProbe{good}, nil }
	stats, err := svc.hqScanOnce(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Claimed != 1 || stats.Published != 1 {
		t.Fatalf("scan stats=%+v", stats)
	}
}
