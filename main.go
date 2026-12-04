// Package main
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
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

	pm, err := podman.ConnectPodman(ctx)
	if err != nil {
		log.Fatal(err)
	}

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
	_ = router.Close(shutdownCtx)
	api.SaveRequests(shutdownCtx) // the requests counted since the last save
}
