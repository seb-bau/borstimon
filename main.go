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

func prepareDatabase(ctx context.Context, db *sql.DB, admin bool) error {
	if admin {
		var ready bool
		if err := db.QueryRowContext(ctx, "SELECT to_regclass('accounts') IS NOT NULL AND to_regclass('sessions') IS NOT NULL").Scan(&ready); err != nil {
			return err
		}
		if ready {
			return nil
		}
	}
	_, err := db.ExecContext(ctx, schema)
	return err
}

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("BORSTIMON_DSN")
	if dsn == "" {
		dsn = "host=/var/run/postgresql dbname=borstimon user=borstimon sslmode=disable"
	}
	state := os.Getenv("STATE_DIRECTORY")
	store := backupStore{dir: os.Getenv("BORSTIMON_BACKUP_DIR"), state: state, dsn: dsn}
	if len(os.Args) > 1 && (os.Args[1] == "restore" || os.Args[1] == "verify") {
		if store.state == "" {
			store.state = "/var/lib/borstimon"
		}
		if store.dir == "" {
			store.dir = "/var/backups/borstimon"
		}
		if os.Args[1] == "verify" && len(os.Args) == 3 {
			if _, err := store.verify(os.Args[2]); err != nil {
				return err
			}
			fmt.Println("Prüfsummen für Datenbank und Schlüsseldatei stimmen.")
			return nil
		}
		if os.Args[1] == "restore" && len(os.Args) == 5 {
			if err := store.restore(ctx, os.Args[2], os.Args[3], os.Args[4]); err != nil {
				return err
			}
			fmt.Println("Wiederherstellung abgeschlossen. Ziel vor der Umschaltung prüfen.")
			return nil
		}
		return errors.New("Aufruf: borstimon verify KENNUNG oder borstimon restore KENNUNG ZIELDATENBANK ZIELVERZEICHNIS")
	}
	if store.state == "" {
		store.state = ".borstimon"
	}
	if _, err := exec.LookPath("ping"); err != nil {
		return fmt.Errorf("iputils-ping fehlt: %w", err)
	}
	db, err := sql.Open("postgres", dsn+" connect_timeout=5 statement_timeout=10000 jit=off")
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(6)
	if err := prepareDatabase(ctx, db, len(os.Args) > 1); err != nil {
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
	key, err := loadKey(store.state)
	if err != nil {
		return err
	}
	monitor := newMonitor(db, store)
	monitorDone := make(chan struct{})
	go func() { defer close(monitorDone); monitor.run(ctx, key) }()
	server := http.Server{Addr: "127.0.0.1:8787", Handler: monitoredRoutes(db, web, key, monitor), ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		engine{db, runPing}.run(ctx, &monitor.ping)
	}()
	sensorsDone := make(chan struct{})
	go func() { defer close(sensorsDone); sensorEngine{db, key}.run(ctx, &monitor.sensors) }()
	archiveDone := make(chan struct{})
	go func() { defer close(archiveDone); runArchive(ctx, db, &monitor.archive) }()
	alerts := sensorEngine{db, key}
	alertsDone := make(chan struct{})
	mailDone := make(chan struct{})
	reportsDone := make(chan struct{})
	go func() { defer close(reportsDone); alerts.runReports(ctx) }()
	go func() { defer close(alertsDone); alerts.runAlerts(ctx, &monitor.alerts) }()
	go func() { defer close(mailDone); alerts.runMail(ctx, &monitor.mail) }()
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
	<-reportsDone
	<-archiveDone
	<-monitorDone
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
