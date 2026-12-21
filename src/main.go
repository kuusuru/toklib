package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg, err := LoadConfig()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	st, err := OpenStore(cfg.DBPath())
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()
	up, err := NewUpstream(cfg)
	if err != nil {
		log.Fatalf("upstream: %v", err)
	}
	defer up.Close()
	if cfg.LoginReady() {
		ictx, icancel := context.WithTimeout(context.Background(), max(cfg.CollectTimeout, 60*time.Second)+15*time.Second)
		if ok, ierr := up.ImportSessionFile(ictx); ierr != nil {
			log.Printf("session import: %v", ierr)
		} else if ok {
			log.Printf("session import: copied browser session loaded; login=%s", up.LoginState())
		}
		icancel()
	}
	svc := NewService(cfg, up, st)
	defer svc.Close()
	srv, err := NewServer(cfg, svc, st)
	if err != nil {
		log.Fatalf("server: %v", err)
	}
	httpSrv := &http.Server{Addr: cfg.Addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	applyHQConfig(cfg)
	svc.Start(ctx)
	svc.catalogStart(ctx)
	svc.hqStart(ctx)
	go func() {
		log.Printf("toklib listening on %s (proxy=%v, yt-dlp=%v, collector=%v)", cfg.Addr, cfg.UpstreamProxy != "", cfg.YtDlpPath != "", cfg.CollectorReady())
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdown)
	svc.Wait()
	log.Printf("toklib stopped")
}
