package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	c, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	root, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	srv := &http.Server{Addr: c.addr, Handler: newWorker(c, nil), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: c.uploadTimeout + 5*time.Second, WriteTimeout: c.uploadTimeout + 310*time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return root }}
	go func() {
		<-root.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	log.Printf("validation-worker listening on %s (max bytes %d, concurrency %d)", c.addr, c.maxBytes, c.concurrency)
	listener, err := net.Listen("tcp", c.addr)
	if err != nil {
		log.Fatal(err)
	}
	if err = srv.Serve(&boundedListener{Listener: listener, slots: make(chan struct{}, 64)}); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	// Shutdown must finish before main exits so request defers remove all uploads.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
