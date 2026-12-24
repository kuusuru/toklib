package main

import (
	"encoding/json"
	"io"
	"net/http"
)

type watchedRequest struct {
	SeriesID string `json:"series_id"`
	Part     int    `json:"part"`
	Mode     string `json:"mode"`
}

func (s *Server) handlePostWatched(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to mark watched"})
		return
	}
	var req watchedRequest
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&req) != nil || !reSeriesID.MatchString(req.SeriesID) || req.Part < 0 || req.Part > 9999 || (req.Mode != "series" && req.Part < 1) {
		writeJSONError(w, ErrBadInput)
		return
	}
	if req.Mode != "one" && req.Mode != "previous" && req.Mode != "series" {
		writeJSONError(w, ErrBadInput)
		return
	}
	var ds DramaSeries
	if _, _, found, err := s.st.CacheGet("series:"+req.SeriesID, &ds); err != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "series not loaded yet"})
		return
	}
	marked, skipped := 0, 0
	for _, part := range ds.Parts {
		switch req.Mode {
		case "one":
			if part.Number != req.Part {
				continue
			}
		case "previous":
			if part.Number > req.Part {
				continue
			}
		}
		id, valid := CanonicalVideoID(part.Video.ID)
		if !valid || part.Video.Paid {
			skipped++
			continue
		}
		dur := int64(part.Video.Duration) * 1000
		if dur <= 0 {
			if prev, ok, _ := s.st.ProgressGet(id, profile); ok && prev.DurationMs > 0 {
				dur = prev.DurationMs
			}
		}
		if dur <= 0 {
			dur = 60_000
		}
		p := Progress{VideoID: id, Handle: part.Video.Creator.Handle, Caption: CleanText(part.Video.Caption, 200), SeriesID: req.SeriesID, Part: part.Number, PositionMs: dur, DurationMs: dur}
		if err := s.st.ProgressPut(p, profile); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not mark watched"})
			return
		}
		marked++
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "marked": marked, "skipped": skipped})
}

func (s *Server) handlePostWatchedUnmark(w http.ResponseWriter, r *http.Request) {
	profile, ok := s.viewer(r).DataProfile()
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in to unmark"})
		return
	}
	var req watchedRequest
	if json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&req) != nil || !reSeriesID.MatchString(req.SeriesID) || req.Part < 1 {
		writeJSONError(w, ErrBadInput)
		return
	}
	var ds DramaSeries
	if _, _, found, err := s.st.CacheGet("series:"+req.SeriesID, &ds); err != nil || !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "series not loaded yet"})
		return
	}
	for _, part := range ds.Parts {
		if part.Number != req.Part {
			continue
		}
		if id, valid := CanonicalVideoID(part.Video.ID); valid {
			_, _ = s.st.ProgressDelete(profile, id)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
