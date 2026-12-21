package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// coldArchive sweeps the whole catalog into the Telegram cold tier, one drama at a time,
// independent of whether anyone watches it.
//
// Progress lives in the SQLite ledger (cold_archive / cold_archive_drama), not in this
// struct, so a restart resumes exactly where the last pass stopped: episodes already
// uploaded are skipped by status, and dramas are visited oldest-swept first, which makes
// every later pass a maintenance cycle that only picks up new episodes.
type coldArchive struct {
	st *Store
	p  *dramaColdPrefetch

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	pause time.Duration
	swept atomic.Int64
}

const (
	defaultArchivePause  = 30 * time.Second
	archiveIdleRetry     = time.Minute
	archiveMinSweepPause = time.Second
)

func newColdArchive(st *Store, p *dramaColdPrefetch, pause time.Duration) *coldArchive {
	if pause < archiveMinSweepPause {
		pause = defaultArchivePause
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &coldArchive{st: st, p: p, ctx: ctx, cancel: cancel, pause: pause}
}

func (a *coldArchive) start() {
	if a == nil {
		return
	}
	a.wg.Add(1)
	go a.loop()
}

func (a *coldArchive) loop() {
	defer a.wg.Done()
	for {
		if a.ctx.Err() != nil {
			return
		}
		picked, err := a.sweepOnce()
		if err != nil {
			log.Printf("cold archive: %v", err)
		}
		wait := a.pause
		if !picked {
			wait = archiveIdleRetry
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// sweepOnce archives one drama and reports whether one was picked up. It returns only
// after that drama's episodes are processed (or the context ends), so the bounded upload
// queue is never flooded by the next drama.
func (a *coldArchive) sweepOnce() (bool, error) {
	dramaID, ok, err := a.st.ArchiveNextDrama()
	if err != nil || !ok {
		return false, err
	}
	if err := a.st.ArchiveTouchDrama(dramaID, time.Now()); err != nil {
		return false, err
	}
	if !a.p.startServer(dramaID) {
		return false, nil
	}
	a.p.waitDrama(a.ctx, dramaID)
	a.p.forget(dramaID)
	a.swept.Add(1)
	return true, nil
}

// Stats reports how many dramas this process has swept, for the log line and tests.
func (a *coldArchive) Stats() int64 {
	if a == nil {
		return 0
	}
	return a.swept.Load()
}

// close stops the sweep and waits for the drama in flight to finish or be cancelled.
func (a *coldArchive) close() {
	if a == nil {
		return
	}
	a.cancel()
	a.wg.Wait()
}
