package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// refreshWorkerScript answers a creator-profile batch that does NOT contain the target
// episode, then a full video resolve that does. It proves RefreshMediaKey cannot report a
// profile refresh as a repair when the media row was never rewritten.
const refreshWorkerScript = `'use strict';
const readline = require('readline');
const mediaBase = process.env.FAKE_MEDIA_BASE || 'https://cdn.example';
const rl = readline.createInterface({ input: process.stdin });
rl.on('line', (line) => {
  let r = {}; try { r = JSON.parse(line); } catch (e) { return; }
  const reply = (o) => { o.id = r.id; process.stdout.write(JSON.stringify(o) + '\n'); };
  if (r.mode === 'profile') {
    const other = '7715000000000000001';
    return reply({ ok: true, kind: 'feed', items: [{ id: other, desc: 'Other clip', createTime: 1797400000, isAd: false, author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, stats: { playCount: 1 }, video: { duration: 30, cover: mediaBase + '/cover/' + other + '.jpg', playAddr: mediaBase + '/old/' + other + '.mp4', downloadAddr: mediaBase + '/old/' + other + '-dl.mp4', bitrateInfo: [] } }], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: [{ name: 'sessionid', value: 'fresh' }], user_agent: 'FakeUA/1.0', has_more: false });
  }
  if (r.mode === 'video') {
    const id = String(r.arg);
    return reply({ ok: true, kind: 'video', items: [{ id, desc: 'Episode', createTime: 1797400001, isAd: false, author: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, stats: { playCount: 1 }, video: { duration: 30, cover: mediaBase + '/cover/' + id + '.jpg', playAddr: mediaBase + '/video/' + id + '.mp4', downloadAddr: mediaBase + '/video/' + id + '-dl.mp4', bitrateInfo: [] } }], creator: { id: '9', uniqueId: 'skybridgetv_ca_01', nickname: 'Skybridge TV' }, playlist: '', cookies: [], user_agent: 'FakeUA/1.0', has_more: false });
  }
  return reply({ ok: false, error: 'unexpected command' });
});
`

func TestRefreshMediaKeyReResolvesWhenProfileMisses(t *testing.T) {
	env := newStage2TestEnvWorker(t, "active", refreshWorkerScript)
	id := fakeEpisodeID(5)
	if err := env.st.CachePut("video:"+id, Video{ID: id, Creator: Creator{Handle: "skybridgetv_ca_01"}}, time.Minute); err != nil {
		t.Fatal(err)
	}
	stale := env.upstream.URL + "/stale/" + id + ".mp4"
	if err := env.st.MediaPut(ProxyStream{Key: "v:" + id, URL: stale, Kind: "video", ContentType: "video/mp4"}); err != nil {
		t.Fatal(err)
	}
	row, ok, err := env.svc.RefreshMediaKey(context.Background(), "v:"+id)
	if err != nil || !ok {
		t.Fatalf("refresh ok=%v err=%v", ok, err)
	}
	if row.URL == stale || !strings.Contains(row.URL, "/video/"+id+".mp4") {
		t.Fatalf("media row was not re-resolved: %q", row.URL)
	}
	if stored, found, _ := env.st.MediaGet("v:" + id); !found || stored.URL != row.URL {
		t.Fatalf("stored row %q != returned %q", stored.URL, row.URL)
	}
}
