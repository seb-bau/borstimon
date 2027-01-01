package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
)

func main() {
	if err := serve(); err != nil {
		log.Fatal(err)
	}
}

func serve() error {
	if _, err := exec.LookPath("ping"); err != nil {
		return fmt.Errorf("iputils-ping fehlt: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("BORSTIMON_DSN")
	if dsn == "" {
		dsn = "host=/var/run/postgresql dbname=borstimon user=borstimon sslmode=disable"
	}
	db, err := sql.Open("postgres", dsn+" connect_timeout=5 statement_timeout=10000 jit=off")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(6)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("Datenbank: %w", err)
	}
	if len(os.Args) > 1 {
		return adminCommand(db, os.Args[1:])
	}
	web := os.Getenv("BORSTIMON_WEB")
	if web == "" {
		web = "prototype"
	}
	if _, err := os.Stat(web + "/live.html"); err != nil {
		return err
	}
	key, err := loadKey(os.Getenv("STATE_DIRECTORY"))
	if err != nil {
		return err
	}
	server := http.Server{Addr: "127.0.0.1:8787", Handler: routes(db, web, key), ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		engine{db, runPing}.run(ctx)
	}()
	sensorsDone := make(chan struct{})
	go func() { defer close(sensorsDone); sensorEngine{db, key}.run(ctx) }()
	archiveDone := make(chan struct{})
	go func() { defer close(archiveDone); runArchive(ctx, db) }()
	alerts := sensorEngine{db, key}
	alertsDone := make(chan struct{})
	mailDone := make(chan struct{})
	go func() { defer close(alertsDone); alerts.runAlerts(ctx) }()
	go func() { defer close(mailDone); alerts.runMail(ctx) }()
	failed := make(chan error, 1)
	go func() {
		log.Printf("BorstiMon läuft auf http://%s", server.Addr)
		failed <- server.ListenAndServe()
	}()
	select {
	case err = <-failed:
		stop()
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = server.Shutdown(shutdown)
	}
	<-done
	<-sensorsDone
	<-alertsDone
	<-mailDone
	<-archiveDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
