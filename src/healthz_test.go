package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func healthzGet(t *testing.T, s *Server) (*httptest.ResponseRecorder, healthzResponse) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleHealthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	var resp healthzResponse
	if rec.Code != http.StatusServiceUnavailable {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode %q: %v", rec.Body.String(), err)
		}
	}
	return rec, resp
}

func latestMigrationVersion(t *testing.T) int {
	t.Helper()
	ms, err := loadMigrations()
	if err != nil || len(ms) == 0 {
		t.Fatalf("load migrations: %d, %v", len(ms), err)
	}
	return ms[len(ms)-1].version
}

func TestHealthzDBOK(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "healthz.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rec, resp := healthzGet(t, &Server{st: st})
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
	if resp.Commit == "" {
		t.Fatal("commit is empty")
	}
	var applied int
	if err := st.db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if resp.Schema != applied || resp.Schema != latestMigrationVersion(t) {
		t.Fatalf("schema=%d, applied=%d, latest=%d", resp.Schema, applied, latestMigrationVersion(t))
	}
	if !resp.DBOK {
		t.Fatalf("db_ok=false: %s", rec.Body.String())
	}
	if resp.TgS3OK != nil {
		t.Fatalf("tg_s3_ok=%v with no cold tier, want null", *resp.TgS3OK)
	}
}

func TestHealthzTgS3Disabled(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "healthz.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rec, resp := healthzGet(t, &Server{st: st, svc: &Service{mediaCache: &MediaCache{}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if resp.TgS3OK != nil {
		t.Fatalf("tg_s3_ok=%v, want null when no cold tier is attached", *resp.TgS3OK)
	}
	if !strings.Contains(rec.Body.String(), `"tg_s3_ok":null`) {
		t.Fatalf("body does not encode null: %s", rec.Body.String())
	}
}

func TestHealthzDBDown(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "healthz.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	rec, resp := healthzGet(t, &Server{st: st})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503", rec.Code)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["db_ok"] != false {
		t.Fatalf("db_ok=%v, want false", raw["db_ok"])
	}
	if resp.DBOK {
		t.Fatal("db_ok decoded true on a closed store")
	}
}

func TestHealthzNoSecrets(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(filepath.Join(dir, "healthz.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rec, _ := healthzGet(t, &Server{st: st})
	body := rec.Body.String()
	for _, leak := range []string{dir, "healthz.db", "password", "token", "secret", "tg-s3", "http://", "https://"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(leak)) {
			t.Fatalf("body leaks %q: %s", leak, body)
		}
	}
}
