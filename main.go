// Package main
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"Yokify/podman"
	"Yokify/proxy"
	"Yokify/server"
	"Yokify/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	resetAccount := flag.Bool("reset-account", false,
		"delete the account and its sessions, so the next launch asks for a new one, then exit")
	flag.Parse()

	dbPath, err := store.DefaultPath()
	if err != nil {
		log.Fatal(err)
	}
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	log.Printf("database: %s", dbPath)
	if *resetAccount {
		if err := db.DeleteUser(ctx); err != nil {
			log.Fatal(err)
		}
		log.Print("account deleted; the next launch asks for a new one")
		return
	}

	pm, err := podman.ConnectPodman(ctx)
	if err != nil {
		log.Fatal(err)
	}
	unfinished, err := db.FailUnfinished(ctx)
	if err != nil {
		log.Fatal(err)
	}
	if unfinished > 0 {
		log.Printf("marked %d unfinished deployment(s) as failed", unfinished)
	}

	router := proxy.NewBuiltin()
	api := server.New(pm, db, router)
	api.RestoreRoutes(ctx)
	api.StartPublishing(ctx, filepath.Dir(dbPath))
	go api.CountRequests(ctx)
	srv := &http.Server{Addr: "127.0.0.1:8080", Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	api.StopPublishing(shutdownCtx)
	_ = router.Close(shutdownCtx)
	api.SaveRequests(shutdownCtx) // the requests counted since the last save
}
