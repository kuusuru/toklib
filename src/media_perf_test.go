package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Synthetic 2000x3000 JPEG (smooth gradient, so JPEG compresses the way a
// real photo does) pushed through serveDiskImage with ?w= variants. Budgets
// from the GTMetrix audit: card 320 <=40KB, hero 1080 <=250KB, video cover
// 480 <=60KB, avatar 96 <=8KB; unknown w falls back byte-for-byte.
func TestPerfPosterBudgets(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2000, 3000))
	for y := 0; y < 3000; y += 4 {
		for x := 0; x < 2000; x += 4 {
			c := color.RGBA{uint8(x * 255 / 2000), uint8(y * 255 / 3000), uint8((x + y) * 255 / 5000), 255}
			for dy := 0; dy < 4 && y+dy < 3000; dy++ {
				for dx := 0; dx < 4 && x+dx < 2000; dx++ {
					img.SetRGBA(x+dx, y+dy, c)
				}
			}
		}
	}
	var big bytes.Buffer
	if err := jpeg.Encode(&big, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	bigJPEG := big.Bytes()
	if len(bigJPEG) < 100<<10 {
		t.Fatalf("synthetic source too small: %d bytes", len(bigJPEG))
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(bigJPEG)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	cfg := &Config{
		DataDir: dir, MediaCacheDir: filepath.Join(dir, "media-cache"),
		CollectTimeout: 5 * time.Second, RequestTimeout: 5 * time.Second,
		MaxBodyBytes: 8 << 20, MaxUpstreamConcurrency: 2, UpstreamMinInterval: 0,
	}
	st, err := OpenStore(filepath.Join(dir, "perf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	up, err := NewUpstream(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	up.mobileBase, up.webBase = upstream.URL, upstream.URL
	svc := NewService(cfg, up, st)
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(srv.Handler())
	defer app.Close()

	const dramaID = "7715233405928641556"
	if err := st.MediaPut(ProxyStream{Key: "d:" + dramaID, URL: upstream.URL + "/big/" + dramaID, Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	if err := st.MediaPut(ProxyStream{Key: "a:skybridgetv", URL: upstream.URL + "/big/avatar", Kind: "image", ContentType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}
	get := func(path string) (int, []byte) {
		resp, err := http.Get(app.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	widthOf := func(b []byte) int {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("decode config: %v", err)
		}
		return cfg.Width
	}

	for _, tc := range []struct {
		w, budget int
	}{
		{w: 320, budget: 40 << 10},
		{w: 480, budget: 60 << 10},
		{w: 1080, budget: 250 << 10},
	} {
		if status, b := get("/s/d/" + dramaID + "?w=" + strconv.Itoa(tc.w)); status != http.StatusOK {
			t.Fatalf("w=%d status = %d", tc.w, status)
		} else if len(b) > tc.budget || widthOf(b) != tc.w {
			t.Fatalf("w=%d: %d bytes, width %d; budget %d, width %d", tc.w, len(b), widthOf(b), tc.budget, tc.w)
		}
	}
	// Unknown w falls back to the stored compressed master (<=1080 wide,
	// <=250KB), not the full-size upstream JPEG.
	if status, b := get("/s/d/" + dramaID + "?w=9999"); status != http.StatusOK || len(b) > 250<<10 || bytes.Equal(b, bigJPEG) || widthOf(b) > 1080 {
		t.Fatalf("bad w: status %d, %d bytes vs source %d", status, len(b), len(bigJPEG))
	}
	if _, err := os.Stat(filepath.Join(cfg.MediaCacheDir, "images")); err != nil {
		t.Fatalf("images dir missing: %v", err)
	}
	// Avatar variant.
	if status, b := get("/s/a/skybridgetv?w=96"); status != http.StatusOK || len(b) > 8<<10 || widthOf(b) != 96 {
		t.Fatalf("avatar w=96: status %d, %d bytes, width %d", status, len(b), widthOf(b))
	}
}
