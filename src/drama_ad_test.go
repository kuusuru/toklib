package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isAdDramaItem mirrors the reported live SSR item: a real drama episode whose single-video
// itemStruct carries isAd:true alongside dramaInfo and playable media.
func isAdDramaItem(id string) map[string]any {
	return map[string]any{
		"id": id, "desc": "My GOD Only Says Yes Episode 1", "createTime": int64(1797400000),
		"isAd": true, "privateItem": false,
		"author": map[string]any{"id": "9", "uniqueId": "skybridgetv_ca_01", "nickname": "Skybridge TV"},
		"stats":  map[string]any{"diggCount": 4434, "commentCount": 201},
		"video": map[string]any{
			"duration": 273, "width": 576, "height": 1024,
			"playAddr":     "https://v16-webapp-prime.tiktok.com/video/" + id + ".mp4",
			"downloadAddr": "https://v16-webapp-prime.tiktok.com/video/" + id + "-dl.mp4",
			"cover":        "https://p16.tiktokcdn.com/" + id + ".jpg",
			"bitrateInfo":  []any{map[string]any{"Bitrate": 1}},
		},
		"dramaInfo": map[string]any{"dramaName": "My GOD Only Says Yes", "isLimitedFree": true},
	}
}

func videoMap(m map[string]any) map[string]any { return m["video"].(map[string]any) }

func videoMedia(media []ProxyStream, id string) (ProxyStream, bool) {
	for _, row := range media {
		if row.Key == "v:"+id {
			return row, true
		}
	}
	return ProxyStream{}, false
}

func TestSingleVideoIsAdDramaMapping(t *testing.T) {
	const id = "7715280724953156885"

	t.Run("single video allows organic drama isAd item", func(t *testing.T) {
		item := isAdDramaItem(id)
		if _, _, ok := MapItem(item); ok {
			t.Fatal("MapItem (feed/profile) mapped an isAd:true item")
		}
		v, media, ok := MapVideoItem(item)
		if !ok || v.ID != id || v.Paid || !v.HasPlay || v.Play != "/s/v/"+id || v.Caption == "" {
			t.Fatalf("MapVideoItem = ok:%v video:%+v", ok, v)
		}
		row, found := videoMedia(media, id)
		if !found || row.URL != "https://v16-webapp-prime.tiktok.com/video/"+id+".mp4" || row.ContentType != "video/mp4" {
			t.Fatalf("video media row = found:%v row:%+v", found, row)
		}
	})

	cases := []struct {
		name     string
		edit     func(m map[string]any)
		wantOK   bool
		wantPaid bool
	}{
		{"isAd drama with playAddr and downloadAddr", func(m map[string]any) {}, true, false},
		{"isAd drama with downloadAddr only", func(m map[string]any) { delete(videoMap(m), "playAddr") }, true, false},
		{"isAd drama without playable media", func(m map[string]any) {
			delete(videoMap(m), "playAddr")
			delete(videoMap(m), "downloadAddr")
		}, false, false},
		{"isAd without dramaInfo", func(m map[string]any) { delete(m, "dramaInfo") }, false, false},
		{"isAd with empty dramaInfo", func(m map[string]any) { m["dramaInfo"] = map[string]any{} }, false, false},
		{"isAd plus isSponsored", func(m map[string]any) { m["isSponsored"] = true }, false, false},
		{"isAd plus isLive", func(m map[string]any) { m["isLive"] = true }, false, false},
		{"isAd paid drama maps paid, never streams", func(m map[string]any) { m["isPaidContent"] = true }, true, true},
		{"isAd locked drama maps paid, never streams", func(m map[string]any) { m["isLocked"] = true }, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := isAdDramaItem(id)
			tc.edit(item)
			if _, _, ok := MapItem(item); ok {
				t.Fatal("feed/profile MapItem must still drop every isAd:true item")
			}
			v, media, ok := MapVideoItem(item)
			if ok != tc.wantOK {
				t.Fatalf("MapVideoItem ok=%v want %v (video=%+v)", ok, tc.wantOK, v)
			}
			if !ok {
				return
			}
			if v.Paid != tc.wantPaid {
				t.Fatalf("Paid=%v want %v", v.Paid, tc.wantPaid)
			}
			row, hasRow := videoMedia(media, id)
			if tc.wantPaid {
				if v.HasPlay || v.Play != "" || hasRow {
					t.Fatalf("paid item can stream: video=%+v media=%+v", v, media)
				}
				v = AttachLocalRoutes(v)
				if v.HasPlay || v.Play != "" {
					t.Fatalf("paid item got a local play route: %+v", v)
				}
			} else if !v.HasPlay || v.Play != "/s/v/"+id || !hasRow || row.URL == "" {
				t.Fatalf("free drama not playable: video=%+v media=%+v", v, media)
			}
		})
	}

	t.Run("ordinary item still maps both ways", func(t *testing.T) {
		item := isAdDramaItem(id)
		item["isAd"] = false
		v1, _, ok1 := MapItem(item)
		v2, _, ok2 := MapVideoItem(item)
		if !ok1 || !ok2 || !v1.HasPlay || !v2.HasPlay || v1.Paid || v2.Paid {
			t.Fatalf("normal item: feed=%v/%+v video=%v/%+v", ok1, v1, ok2, v2)
		}
	})
}

func TestCollectorModeOnlyAllowsIsAdDramaForVideo(t *testing.T) {
	const id = "7715280724953156885"
	u := &Upstream{}
	payload := func(item map[string]any) map[string]any {
		return map[string]any{"ok": true, "items": []any{item}, "cookies": []any{}, "has_more": false}
	}

	feed, err := u.mapCollectorResult(payload(isAdDramaItem(id)), "feed")
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Videos) != 0 || feed.Dropped != 1 {
		t.Fatalf("feed mode kept isAd item: videos=%d dropped=%d", len(feed.Videos), feed.Dropped)
	}

	video, err := u.mapCollectorResult(payload(isAdDramaItem(id)), "video")
	if err != nil {
		t.Fatal(err)
	}
	if len(video.Videos) != 1 || video.Videos[0].ID != id || !video.Videos[0].HasPlay || video.Videos[0].Paid {
		t.Fatalf("video mode lost isAd drama: %+v", video.Videos)
	}
	if _, found := videoMedia(video.Media, id); !found {
		t.Fatalf("video mode missing playable media row: %+v", video.Media)
	}

	ad := isAdDramaItem(id)
	delete(ad, "dramaInfo")
	videoAd, err := u.mapCollectorResult(payload(ad), "video")
	if err != nil {
		t.Fatal(err)
	}
	if len(videoAd.Videos) != 0 || videoAd.Dropped != 1 {
		t.Fatalf("true ad without dramaInfo mapped in video mode: videos=%d dropped=%d", len(videoAd.Videos), videoAd.Dropped)
	}
}

const fakeIsAdDramaWorker = `'use strict';
const fs = require('fs');
const path = require('path');
const readline = require('readline');
const calls = path.join(__dirname, 'calls.log');
const item = (id, paid, drama) => {
  const it = {
    id, desc: 'My GOD Only Says Yes Episode 1', createTime: 1797400000, isAd: true, privateItem: false,
    author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' },
    stats: { diggCount: 4434, commentCount: 201 },
    video: {
      duration: 273, width: 576, height: 1024,
      playAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '.mp4',
      downloadAddr: 'https://v16-webapp-prime.tiktok.com/video/' + id + '-dl.mp4',
      cover: 'https://p16.tiktokcdn.com/' + id + '.jpg',
      bitrateInfo: [{ Bitrate: 1 }],
    },
  };
  if (drama) it.dramaInfo = { dramaName: 'My GOD Only Says Yes', isLimitedFree: true };
  if (paid) it.isPaidContent = true;
  return it;
};
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  fs.appendFileSync(calls, JSON.stringify({ mode: r.mode || r.cmd || '', useSession: !!r.useSession }) + '\n');
  if (r.mode === 'video' && r.useSession) {
    const paid = r.arg === '7715280724953156886';
    const drama = r.arg !== '7715280724953156887';
    return reply({ ok: true, kind: 'video', items: [item(r.arg, paid, drama)], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: [{ name: 'sessionid', value: 'fake-session-id-value-123456', domain: '.tiktok.com' }], user_agent: 'FakeUA/1.0', has_more: false });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`

func TestSessionVideoIsAdDramaResolves(t *testing.T) {
	const (
		id     = "7715280724953156885"
		paidID = "7715280724953156886"
		adID   = "7715280724953156887"
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><body>login-gated video</body></html>`))
	}))
	defer upstream.Close()

	newSession := func(t *testing.T) (*Upstream, *Config, string) {
		t.Helper()
		cfg, dir := newSessionTestConfig(t)
		if err := os.WriteFile(filepath.Join(dir, "collect.js"), []byte(fakeIsAdDramaWorker), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "login-state.json"), []byte(`{"state":"active"}`), 0o600)
		up, err := NewUpstream(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(up.Close)
		up.mobileBase, up.webBase = upstream.URL, upstream.URL
		return up, cfg, dir
	}

	t.Run("reported isAd drama resolves to local playable route", func(t *testing.T) {
		up, cfg, dir := newSession(t)
		st, err := OpenStore(filepath.Join(dir, "toklib.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		svc := NewService(cfg, up, st)
		res, err := svc.ResolveInput(context.Background(), "https://www.tiktok.com/@skybridgetv_ca_01/video/"+id)
		if err != nil {
			t.Fatalf("ResolveInput: %v", err)
		}
		if res.Kind != "video" || res.Video == nil || res.Video.ID != id || res.Video.Paid || !res.Video.HasPlay || res.Video.Play != "/s/v/"+id {
			t.Fatalf("resolve result = %+v video=%+v", res, res.Video)
		}
		row, ok, err := st.MediaGet("v:" + id)
		if err != nil || !ok || row.URL != "https://v16-webapp-prime.tiktok.com/video/"+id+".mp4" || !strings.Contains(row.Cookie, "sessionid=fake-session-id-value-123456") {
			t.Fatalf("stored video media ok=%v err=%v row=%+v", ok, err, row)
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		if !strings.Contains(string(calls), `"mode":"video","useSession":true`) {
			t.Fatalf("session video mode was not called: %s", calls)
		}
	})

	t.Run("paid isAd drama never gets media or play route", func(t *testing.T) {
		up, cfg, dir := newSession(t)
		st, err := OpenStore(filepath.Join(dir, "toklib.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		svc := NewService(cfg, up, st)
		res, err := svc.ResolveInput(context.Background(), "https://www.tiktok.com/@skybridgetv_ca_01/video/"+paidID)
		if err != nil {
			t.Fatalf("ResolveInput: %v", err)
		}
		if res.Video == nil || res.Video.ID != paidID || !res.Video.Paid || res.Video.HasPlay || res.Video.Play != "" {
			t.Fatalf("paid resolve result = %+v", res.Video)
		}
		if row, ok, err := st.MediaGet("v:" + paidID); err != nil || ok {
			t.Fatalf("paid video media stored: ok=%v err=%v row=%+v", ok, err, row)
		}
	})

	t.Run("true ad without dramaInfo still fails session video", func(t *testing.T) {
		up, _, _ := newSession(t)
		if _, err := up.FetchVideo(context.Background(), adID); err == nil || !errors.Is(err, ErrNoItems) {
			t.Fatalf("FetchVideo ad err = %v, want ErrNoItems", err)
		}
	})
}
