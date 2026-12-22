package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// HQ media gate.
//
// Every catalog row carries one status:
//
//	ingested -> scanning -> published | quarantined
//
// A row is ingested when it is first written to the catalog, scanning while the media
// prober inspects its episodes, and then published (every sampled episode passed) or
// quarantined (one failed and the drama is hidden from the hub). An admin override may
// move a row to either end state and is recorded, so a later scan never silently undoes a
// human decision.
//
// The prober needs ffprobe. When it is missing the row is left in scanning with a reason
// and retried later: a machine without ffmpeg must degrade, never crash or quarantine
// good media by mistake.

// HQStatus is the gate state of one catalog row.
type HQStatus string

const (
	HQIngested    HQStatus = "ingested"
	HQScanning    HQStatus = "scanning"
	HQPublished   HQStatus = "published"
	HQQuarantined HQStatus = "quarantined"
)

// hqAllStatuses is the documented set, in machine order.
var hqAllStatuses = []HQStatus{HQIngested, HQScanning, HQPublished, HQQuarantined}

// hqTransitions is the whole state machine. Published and quarantined are terminal for
// the scanner; only an admin override moves a row out of them (hqSetOverride).
var hqTransitions = map[HQStatus][]HQStatus{
	HQIngested:    {HQScanning},
	HQScanning:    {HQPublished, HQQuarantined},
	HQPublished:   {},
	HQQuarantined: {},
}

// hqCanTransition reports whether the scanner may move from -> to.
func hqCanTransition(from, to HQStatus) bool {
	for _, next := range hqTransitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// hqValidStatus reports whether s is one of the documented values.
func hqValidStatus(s HQStatus) bool {
	for _, v := range hqAllStatuses {
		if v == s {
			return true
		}
	}
	return false
}

// Thresholds for a publishable episode. "720p" is the short side of the frame, so a
// vertical 720x1280 passes and a 404x720 fails; vertical means the height is the long side.
// The bitrate floor is total stream bitrate. Each is a variable so a test (or a future
// config knob) can move it without changing the rule.
var (
	hqMinHeight      = 720
	hqMinBitrate     = int64(500_000) // bits per second
	hqMinDurationMs  = int64(3000)
	hqSampleEpisodes = 3
	// hqGateEnabled is the process-wide switch behind TOKLIB_HQ_GATE. When it is off,
	// ingest writes rows straight to published, exactly as before the gate existed.
	hqGateEnabled = true
)

// applyHQConfig copies the operator's knobs onto the gate. A zero or negative value keeps
// the built-in default, so an empty env file never disables a check by accident.
func applyHQConfig(c *Config) {
	if c == nil {
		return
	}
	hqGateEnabled = c.HQGate
	if c.HQMinHeight > 0 {
		hqMinHeight = c.HQMinHeight
	}
	if c.HQMinBitrate > 0 {
		hqMinBitrate = c.HQMinBitrate
	}
	if c.HQProbeEpisodes > 0 {
		hqSampleEpisodes = c.HQProbeEpisodes
	}
}

// MediaProbe is what ffprobe reported for one episode file. Missing values are zero.
type MediaProbe struct {
	Width      int    `json:"width,omitempty"`
	Height     int    `json:"height,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Bitrate    int64  `json:"bitrate,omitempty"`
	HasAudio   bool   `json:"has_audio"`
	VideoCodec string `json:"video_codec,omitempty"`
	AudioCodec string `json:"audio_codec,omitempty"`
}

// HQVerdict is the decision for one probed episode, with the reasons that carried it.
type HQVerdict struct {
	Pass    bool     `json:"pass"`
	Reasons []string `json:"reasons,omitempty"`
}

// hqEvaluate applies the HQ rules to one probe:
//   - a video stream with real dimensions,
//   - vertical (height greater than width),
//   - at least 720p on the short side,
//   - an audio track,
//   - not a stub clip (duration known and below the floor),
//   - total bitrate at or above the floor when it is known.
//
// An unknown bitrate is noted, not failed: ffprobe omits it for some containers, and a
// gate must not quarantine good media because a number is missing.
func hqEvaluate(p MediaProbe) HQVerdict {
	var reasons []string
	if p.Width <= 0 || p.Height <= 0 {
		reasons = append(reasons, "no video dimensions")
	} else {
		if p.Height <= p.Width {
			reasons = append(reasons, fmt.Sprintf("not vertical (%dx%d)", p.Width, p.Height))
		}
		short := p.Width
		if p.Height < short {
			short = p.Height
		}
		if short < hqMinHeight {
			reasons = append(reasons, fmt.Sprintf("short side %d below %dp", short, hqMinHeight))
		}
	}
	if !p.HasAudio {
		reasons = append(reasons, "no audio track")
	}
	if p.DurationMs > 0 && p.DurationMs < hqMinDurationMs {
		reasons = append(reasons, fmt.Sprintf("duration %dms below %dms", p.DurationMs, hqMinDurationMs))
	}
	if p.Bitrate > 0 && p.Bitrate < hqMinBitrate {
		reasons = append(reasons, fmt.Sprintf("bitrate %dkbps below %dkbps", p.Bitrate/1000, hqMinBitrate/1000))
	}
	return HQVerdict{Pass: len(reasons) == 0, Reasons: reasons}
}

// hqAggregate combines every sampled episode of one drama. It passes only when at least
// one episode was probed and all of them pass; the reasons are deduped and bounded.
func hqAggregate(probes []MediaProbe) HQVerdict {
	if len(probes) == 0 {
		return HQVerdict{Pass: false, Reasons: []string{"no episode could be probed"}}
	}
	seen := map[string]bool{}
	var reasons []string
	for _, p := range probes {
		v := hqEvaluate(p)
		for _, reason := range v.Reasons {
			if !seen[reason] {
				seen[reason] = true
				reasons = append(reasons, reason)
			}
		}
	}
	out := HQVerdict{Pass: len(reasons) == 0, Reasons: reasons}
	if len(out.Reasons) > 4 {
		out.Reasons = out.Reasons[:4]
	}
	return out
}

// errHQProbeUnavailable means ffprobe is not installed. The caller leaves the row in
// scanning instead of guessing.
var errHQProbeUnavailable = errors.New("ffprobe is not available")

// hqLookPath and hqProbeFile are variables so a test can substitute a fake ffprobe, the
// same way the cold retry tests shorten their backoff.
var (
	hqLookPath  = exec.LookPath
	hqProbeFile = probeMediaFile
	// hqProbeDramaFn is the episode prober. A test replaces it to exercise the
	// publish/quarantine decision without downloading media.
	hqProbeDramaFn = func(s *Service, ctx context.Context, dramaID string) ([]MediaProbe, error) {
		return s.hqProbeDrama(ctx, dramaID)
	}
)

// ffprobeDoc is the subset of ffprobe's JSON that the gate reads. ffprobe prints numbers
// as strings.
type ffprobeDoc struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		CodecName string `json:"codec_name"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Duration  string `json:"duration"`
		BitRate   string `json:"bit_rate"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
		BitRate  string `json:"bit_rate"`
		Size     string `json:"size"`
	} `json:"format"`
}

func parseFFProbeJSON(raw []byte) (MediaProbe, error) {
	var doc ffprobeDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return MediaProbe{}, fmt.Errorf("ffprobe json: %w", err)
	}
	var p MediaProbe
	for _, st := range doc.Streams {
		switch st.CodecType {
		case "video":
			if st.Width > p.Width || st.Height > p.Height || p.VideoCodec == "" {
				p.Width, p.Height = st.Width, st.Height
				p.VideoCodec = st.CodecName
			}
		case "audio":
			p.HasAudio = true
			if p.AudioCodec == "" {
				p.AudioCodec = st.CodecName
			}
		}
	}
	if d, err := strconv.ParseFloat(doc.Format.Duration, 64); err == nil && d > 0 {
		p.DurationMs = int64(d * 1000)
	}
	if b, err := strconv.ParseInt(doc.Format.BitRate, 10, 64); err == nil && b > 0 {
		p.Bitrate = b
	} else if size, err := strconv.ParseInt(doc.Format.Size, 10, 64); err == nil && size > 0 && p.DurationMs > 0 {
		p.Bitrate = size * 8 * 1000 / p.DurationMs
	}
	return p, nil
}

// probeMediaFile runs ffprobe on one local file. It returns errHQProbeUnavailable when
// ffprobe is missing, so the caller can tell "no tool" from "bad media".
func probeMediaFile(path string) (MediaProbe, error) {
	bin, err := hqLookPath("ffprobe")
	if err != nil {
		return MediaProbe{}, errHQProbeUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	out, err := cmd.Output()
	if err != nil {
		return MediaProbe{}, fmt.Errorf("ffprobe: %w", err)
	}
	return parseFFProbeJSON(out)
}

// --- store: the machine on catalog rows ---

// HQState is one row's gate state, as the admin API returns it.
type HQState struct {
	DramaID   string   `json:"drama_id"`
	Status    HQStatus `json:"status"`
	Reason    string   `json:"reason,omitempty"`
	Override  string   `json:"override,omitempty"`
	CheckedAt int64    `json:"checked_at,omitempty"`
}

// CatalogHQGet reads one row's gate state.
func (s *Store) CatalogHQGet(id string) (HQState, bool, error) {
	canonical, ok := CanonicalVideoID(id)
	if !ok {
		return HQState{}, false, nil
	}
	var st HQState
	st.DramaID = canonical
	err := s.reader().QueryRow(`SELECT hq_status,hq_reason,hq_override,hq_checked_at FROM drama_catalog WHERE id=?`, canonical).
		Scan(&st.Status, &st.Reason, &st.Override, &st.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return HQState{}, false, nil
	}
	return st, err == nil, err
}

// CatalogHQSet moves a row along the scanner's machine. It refuses a transition the
// machine does not allow and a row an admin already decided, and reports whether the row
// changed.
func (s *Store) CatalogHQSet(id string, to HQStatus, reason string) (bool, error) {
	if !hqValidStatus(to) {
		return false, fmt.Errorf("hq: invalid status %q", to)
	}
	cur, ok, err := s.CatalogHQGet(id)
	if err != nil || !ok {
		return false, err
	}
	if cur.Override != "" || !hqCanTransition(cur.Status, to) {
		return false, nil
	}
	res, err := s.db.Exec(`UPDATE drama_catalog SET hq_status=?, hq_reason=?, hq_checked_at=? WHERE id=? AND hq_status=?`,
		string(to), CleanText(reason, 200), time.Now().Unix(), cur.DramaID, string(cur.Status))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// CatalogHQOverride is the admin decision: publish or quarantine a row whatever its
// status, and remember who decided what so a scan never reverses it.
func (s *Store) CatalogHQOverride(id, action, reason string) (HQState, bool, error) {
	canonical, ok := CanonicalVideoID(id)
	if !ok {
		return HQState{}, false, nil
	}
	var status HQStatus
	switch action {
	case "publish":
		status = HQPublished
	case "quarantine":
		status = HQQuarantined
	default:
		return HQState{}, false, fmt.Errorf("hq: unknown override %q", action)
	}
	res, err := s.db.Exec(`UPDATE drama_catalog SET hq_status=?, hq_override=?, hq_reason=?, hq_checked_at=? WHERE id=?`,
		string(status), action, CleanText(reason, 200), time.Now().Unix(), canonical)
	if err != nil {
		return HQState{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return HQState{}, false, nil
	}
	st, _, err := s.CatalogHQGet(canonical)
	return st, true, err
}

// CatalogHQClaim takes up to limit rows into scanning: fresh ingested rows first, then
// scanning rows whose last attempt is older than retryBefore (a missing ffprobe or media
// that was not reachable yet). It returns the claimed ids.
func (s *Store) CatalogHQClaim(limit int, retryBefore int64) ([]string, error) {
	if limit <= 0 {
		limit = 5
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id FROM drama_catalog
		WHERE hq_override='' AND (hq_status='ingested' OR (hq_status='scanning' AND hq_checked_at<?))
		ORDER BY CASE hq_status WHEN 'ingested' THEN 0 ELSE 1 END, first_seen ASC, id ASC LIMIT ?`, retryBefore, limit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	now := time.Now().Unix()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE drama_catalog SET hq_status='scanning', hq_checked_at=? WHERE id=? AND hq_status IN ('ingested','scanning') AND hq_override=''`, now, id); err != nil {
			return nil, err
		}
	}
	return ids, tx.Commit()
}

// CatalogHQCounts is how many rows hold each status, for the admin view.
func (s *Store) CatalogHQCounts() (map[string]int, error) {
	rows, err := s.reader().Query(`SELECT hq_status, COUNT(*) FROM drama_catalog GROUP BY hq_status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for _, st := range hqAllStatuses {
		out[string(st)] = 0
	}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

// HQRow is one catalog row for the HQ admin list: gate state plus the title the
// admin acts on. DramaID is the canonical series id.
type HQRow struct {
	DramaID   string   `json:"drama_id"`
	Title     string   `json:"title"`
	Status    HQStatus `json:"status"`
	Reason    string   `json:"reason,omitempty"`
	Override  string   `json:"override,omitempty"`
	CheckedAt int64    `json:"checked_at,omitempty"`
}

// CatalogHQList returns rows for the admin view. A status filter limits to one
// machine state; an empty filter returns every row, needs-attention first
// (scanning, ingested, quarantined, then published). Limit is clamped to 1..200.
func (s *Store) CatalogHQList(status string, limit int) ([]HQRow, error) {
	if limit < 1 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT id, title, hq_status, hq_reason, hq_override, hq_checked_at FROM drama_catalog`
	args := []any{}
	if status != "" {
		q += ` WHERE hq_status=?`
		args = append(args, status)
	}
	q += ` ORDER BY CASE hq_status WHEN 'scanning' THEN 0 WHEN 'ingested' THEN 1 WHEN 'quarantined' THEN 2 ELSE 3 END, hq_checked_at DESC, id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.reader().Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HQRow
	for rows.Next() {
		var r HQRow
		if err := rows.Scan(&r.DramaID, &r.Title, &r.Status, &r.Reason, &r.Override, &r.CheckedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// --- scanner ---

// HQScanStats is one scan pass.
type HQScanStats struct {
	Claimed     int `json:"claimed"`
	Published   int `json:"published"`
	Quarantined int `json:"quarantined"`
	Pending     int `json:"pending"`
}

const (
	hqScanBatch    = 5
	hqRetryAfter   = time.Hour
	hqMaxFileBytes = 256 << 20
)

// hqScanOnce claims a few rows and decides each from its probed episodes.
func (s *Service) hqScanOnce(ctx context.Context, limit int) (HQScanStats, error) {
	var stats HQScanStats
	if s == nil || s.st == nil {
		return stats, nil
	}
	ids, err := s.st.CatalogHQClaim(limit, time.Now().Add(-hqRetryAfter).Unix())
	if err != nil {
		return stats, err
	}
	stats.Claimed = len(ids)
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		status, err := s.hqDecide(ctx, id)
		if err != nil {
			log.Printf("hq gate %s: %v", id, err)
		}
		switch status {
		case HQPublished:
			stats.Published++
		case HQQuarantined:
			stats.Quarantined++
		default:
			stats.Pending++
		}
	}
	return stats, nil
}

// hqDecide probes one claimed drama and records the outcome. It returns the status the
// row holds afterwards: published, quarantined, or still scanning when the prober cannot
// deliver a verdict (missing ffprobe, no reachable media).
func (s *Service) hqDecide(ctx context.Context, dramaID string) (HQStatus, error) {
	probes, err := hqProbeDramaFn(s, ctx, dramaID)
	if errors.Is(err, errHQProbeUnavailable) {
		// Graceful degradation: no ffprobe on this machine. Keep the row in scanning,
		// with a reason, and retry after hqRetryAfter. Never crash and never guess.
		if _, serr := s.st.db.Exec(`UPDATE drama_catalog SET hq_reason=?, hq_checked_at=? WHERE id=? AND hq_override='' AND hq_status='scanning'`,
			"ffprobe not available", time.Now().Unix(), dramaID); serr != nil {
			return HQScanning, serr
		}
		return HQScanning, nil
	}
	if err != nil {
		return HQScanning, err
	}
	verdict := hqAggregate(probes)
	if verdict.Pass {
		changed, err := s.st.CatalogHQSet(dramaID, HQPublished, fmt.Sprintf("%d episode(s) passed", len(probes)))
		if err != nil {
			return HQScanning, err
		}
		if changed {
			return HQPublished, nil
		}
		return HQScanning, nil
	}
	changed, err := s.st.CatalogHQSet(dramaID, HQQuarantined, strings.Join(verdict.Reasons, "; "))
	if err != nil {
		return HQScanning, err
	}
	if changed {
		return HQQuarantined, nil
	}
	return HQScanning, nil
}

// hqProbeDrama downloads and probes up to hqSampleEpisodes episodes of one drama. It
// returns errHQProbeUnavailable before any download when ffprobe is missing.
func (s *Service) hqProbeDrama(ctx context.Context, dramaID string) ([]MediaProbe, error) {
	if _, err := hqLookPath("ffprobe"); err != nil {
		return nil, errHQProbeUnavailable
	}
	meta := &Drama{ID: dramaID}
	ds, err := s.DramaSeriesByID(ctx, dramaID, meta, false)
	if err != nil || ds == nil {
		return nil, fmt.Errorf("episode list unavailable: %w", err)
	}
	var ids []string
	for _, part := range ds.Parts {
		if id := part.Video.ID; id != "" {
			ids = append(ids, id)
		}
		if len(ids) >= hqSampleEpisodes {
			break
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no episodes to probe")
	}
	var probes []MediaProbe
	var lastErr error
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		p, err := s.hqProbeEpisode(ctx, id)
		if err != nil {
			log.Printf("hq gate %s episode %s: %v", dramaID, id, err)
			lastErr = err
			continue
		}
		probes = append(probes, p)
	}
	if len(probes) == 0 && lastErr != nil {
		// Nothing was probed: this is a reachability problem, not bad media, so the
		// row stays in scanning instead of being quarantined.
		return nil, lastErr
	}
	return probes, nil
}

// hqProbeEpisode fetches one row and then one episode into a temp file and probes it.
func (s *Service) hqProbeEpisode(ctx context.Context, videoID string) (MediaProbe, error) {
	if _, _, known, _ := s.st.CacheGet("video:"+videoID, &Video{}); !known {
		if _, err := s.ResolveVideo(ctx, videoID, false); err != nil {
			return MediaProbe{}, err
		}
	}
	row, found, err := s.st.MediaGet("v:" + videoID)
	if err != nil {
		return MediaProbe{}, err
	}
	if !found {
		return MediaProbe{}, fmt.Errorf("no media row")
	}
	path, size, err := s.hqFetchEpisode(ctx, row)
	if err != nil {
		return MediaProbe{}, err
	}
	defer os.Remove(path)
	if size == 0 {
		return MediaProbe{}, fmt.Errorf("empty media")
	}
	return hqProbeFile(path)
}

// hqFetchEpisode streams one episode to a temp file, bounded by hqMaxFileBytes, and
// returns its path and size. It never enters the hot media cache.
func (s *Service) hqFetchEpisode(ctx context.Context, row ProxyStream) (string, int64, error) {
	if s.up == nil {
		return "", 0, fmt.Errorf("upstream unavailable")
	}
	resp, err := s.up.OpenMediaCookie(ctx, row.URL, http.MethodGet, "", row.Cookie)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", 0, &upstreamStatusError{status: resp.StatusCode}
	}
	dir := ""
	if s.cfg != nil {
		dir = s.cfg.DataDir
	}
	tmp, err := os.CreateTemp(dir, "hqprobe-*")
	if err != nil {
		return "", 0, err
	}
	size, err := io.Copy(tmp, io.LimitReader(resp.Body, hqMaxFileBytes))
	cerr := tmp.Close()
	if err != nil {
		os.Remove(tmp.Name())
		return "", 0, err
	}
	if cerr != nil {
		os.Remove(tmp.Name())
		return "", 0, cerr
	}
	return tmp.Name(), size, nil
}

// hqStart runs the scanner in the background until ctx ends. It never blocks startup.
func (s *Service) hqStart(ctx context.Context) {
	if s == nil || s.st == nil || s.cfg == nil || !s.cfg.HQGate {
		return
	}
	applyHQConfig(s.cfg)
	interval := s.cfg.HQScanInterval
	if interval < 10*time.Second {
		interval = 10 * time.Second
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			passCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			stats, err := s.hqScanOnce(passCtx, hqScanBatch)
			cancel()
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("hq gate scan: %v", err)
			} else if stats.Claimed > 0 {
				log.Printf("hq gate scan: claimed=%d published=%d quarantined=%d pending=%d", stats.Claimed, stats.Published, stats.Quarantined, stats.Pending)
			}
			timer.Reset(interval)
		}
	}()
}

// --- admin API ---

// handleAdminHQOverride is the admin decision endpoint: it can publish or quarantine a
// row and records the override, so the scanner leaves it alone.
func (s *Server) handleAdminHQOverride(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DramaID string `json:"drama_id"`
		Action  string `json:"action"`
		Reason  string `json:"reason"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body) != nil {
		writeJSONError(w, ErrBadInput)
		return
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	if action != "publish" && action != "quarantine" {
		writeJSONError(w, ErrBadInput)
		return
	}
	st, ok, err := s.st.CatalogHQOverride(body.DramaID, action, body.Reason)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update the gate"})
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "drama not found"})
		return
	}
	s.auditAdmin(r, "hq.override", body.DramaID, "", action+":"+body.Reason)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": st})
}

// handleAdminHQStatus reports the gate counts and the transitions, for the admin view.
func (s *Server) handleAdminHQStatus(w http.ResponseWriter, r *http.Request) {
	counts, err := s.st.CatalogHQCounts()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "gate unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"counts":      counts,
		"statuses":    hqAllStatuses,
		"min_height":  hqMinHeight,
		"min_bitrate": hqMinBitrate,
	})
}

// AdminHQView backs the /admin/hq page: gate counts, the filtered row list, and
// the active filter. Rows carry the same fields the override API returns.
type AdminHQView struct {
	Title    string
	Counts   map[string]int
	Statuses []string
	Filter   string
	Rows     []HQRow
	Total    int
	Error    string
	SignedIn bool
}

// handleAdminHQPage renders the HQ gate admin view: counts from the store, a
// filterable row list, and publish/quarantine override buttons (driven by hq.js
// against /api/admin/hq/override).
func (s *Server) handleAdminHQPage(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("status")
	if filter != "" && !hqValidStatus(HQStatus(filter)) {
		filter = ""
	}
	counts, cerr := s.st.CatalogHQCounts()
	if cerr != nil {
		log.Printf("admin hq counts: %v", cerr)
	}
	rows, err := s.st.CatalogHQList(filter, 100)
	v := AdminHQView{Title: "Admin · HQ gate", Counts: counts, Statuses: []string{"ingested", "scanning", "published", "quarantined"}, Filter: filter, Rows: rows, SignedIn: s.viewer(r).SignedIn()}
	if v.Counts == nil {
		v.Counts = map[string]int{}
		for _, st := range hqAllStatuses {
			v.Counts[string(st)] = 0
		}
	}
	v.Total = 0
	for _, n := range v.Counts {
		v.Total += n
	}
	if err != nil {
		log.Printf("admin hq list %q: %v", filter, err)
		v.Error = "Could not read the gate list."
	}
	s.render(w, "admin_hq", v, http.StatusOK)
}
