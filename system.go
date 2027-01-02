package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const systemSchema = `
CREATE TABLE IF NOT EXISTS backup_plan (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT true,
 at_time time NOT NULL DEFAULT '03:00'
);
INSERT INTO backup_plan DEFAULT VALUES ON CONFLICT DO NOTHING;`

const diagnosticsQuery = `
WITH sensors AS (
 SELECT paused OR NOT schedule_active(schedule_id,now()) AS paused,next_run,busy_until FROM ping_sensors
 UNION ALL SELECT paused OR NOT schedule_active(schedule_id,now()) AS paused,next_run,busy_until FROM snmp_sensors
), waiting AS (
 SELECT next_run FROM sensors WHERE NOT paused AND next_run<=now() AND busy_until<=now()
)
SELECT json_build_object(
 'dbSize',pg_database_size(current_database()),'postgres',current_setting('server_version'),
 'devices',(SELECT count(*) FROM devices),
 'active',count(*) FILTER(WHERE NOT paused),
 'paused',count(*) FILTER(WHERE paused),
 'busy',count(*) FILTER(WHERE NOT paused AND busy_until>now()),
 'waiting',(SELECT count(*) FROM waiting),
 'delay',coalesce((SELECT trunc(extract(epoch FROM now()-min(next_run))) FROM waiting),0),
 'lastPing',(SELECT max(measured_at) FROM ping_samples),
 'lastSensor',(SELECT max(measured_at) FROM snmp_samples),
 'alerts',(SELECT count(*) FROM alert_inputs),
 'mails',(SELECT count(*) FROM alert_events WHERE delivery='pending'),
 'failed',(SELECT count(*) FROM alert_events WHERE delivery='failed' AND happened>=now()-interval '24 hours')
) FROM sensors`

type activity struct {
	mu        sync.Mutex
	last      time.Time
	lastError time.Time
	failures  int
}

func (a *activity) beat(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.last = time.Now()
	if err != nil {
		a.failures++
		a.lastError = a.last
	}
}

func (a *activity) status(now time.Time, timeout time.Duration) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]any{"last": a.last, "late": a.last.IsZero() || now.Sub(a.last) > timeout, "failures": a.failures, "lastError": a.lastError}
}

type hostPoint struct {
	At     time.Time `json:"at"`
	CPU    *float64  `json:"cpu"`
	Memory *float64  `json:"memory"`
	Total  uint64    `json:"total"`
	Used   uint64    `json:"used"`
}

type systemMonitor struct {
	db                                   *sql.DB
	started                              time.Time
	ping, sensors, alerts, mail, archive activity
	mu                                   sync.Mutex
	points                               []hostPoint
	backups                              backupStore
	jobs                                 chan bool
	running                              bool
	problem                              string
}

func newMonitor(db *sql.DB, store backupStore) *systemMonitor {
	return &systemMonitor{db: db, started: time.Now(), backups: store, jobs: make(chan bool, 1)}
}

func (m *systemMonitor) sample(previous string) string {
	stat, _ := os.ReadFile("/proc/stat")
	current, _, _ := strings.Cut(string(stat), "\n")
	point := hostPoint{At: time.Now()}
	if value, ok := cpuPercent([]string{previous, current}); ok {
		point.CPU = &value
	}
	memory, _ := os.ReadFile("/proc/meminfo")
	if total, used, ok := memoryBytes(strings.Split(string(memory), "\n")); ok {
		point.Total, point.Used = total, used
		value := 100 * float64(point.Used) / float64(point.Total)
		point.Memory = &value
	}
	m.mu.Lock()
	m.points = append(m.points, point)
	if len(m.points) > 61 {
		m.points = m.points[1:]
	}
	m.mu.Unlock()
	return current
}

type backupPlan struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"`
}

func (m *systemMonitor) plan(ctx context.Context) (backupPlan, error) {
	var p backupPlan
	err := m.db.QueryRowContext(ctx, "SELECT enabled,to_char(at_time,'HH24:MI') FROM backup_plan").Scan(&p.Enabled, &p.Time)
	return p, err
}

func (m *systemMonitor) setPlan(w http.ResponseWriter, r *http.Request) {
	var plan backupPlan
	if !decode(w, r, &plan) {
		return
	}
	at, err := time.Parse("15:04", plan.Time)
	if err != nil || at.Format("15:04") != plan.Time {
		http.Error(w, "Bitte eine gültige Uhrzeit wählen.", 400)
		return
	}
	_, err = m.db.ExecContext(r.Context(), "UPDATE backup_plan SET enabled=$1,at_time=$2", plan.Enabled, plan.Time)
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *systemMonitor) enqueue(auto bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return false
	}
	m.running = true
	m.problem = ""
	m.jobs <- auto
	return true
}

func (m *systemMonitor) backupNow(w http.ResponseWriter, r *http.Request) {
	if m.backups.dir == "" {
		http.Error(w, "Kein Sicherungsverzeichnis eingerichtet.", 409)
		return
	}
	if !m.enqueue(false) {
		http.Error(w, "Es läuft bereits eine Sicherung.", 409)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func dueToday(plan backupPlan, items []backupRecord, now time.Time) bool {
	if !plan.Enabled || now.Format("15:04") < plan.Time {
		return false
	}
	for _, item := range items {
		if item.Automatic && item.Complete && item.Created.In(now.Location()).Format(time.DateOnly) == now.Format(time.DateOnly) {
			return false
		}
	}
	return true
}

func (m *systemMonitor) runBackups(ctx context.Context, key []byte) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var retry time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if m.backups.dir == "" || now.Before(retry) {
				continue
			}
			plan, err := m.plan(ctx)
			if err != nil {
				log.Printf("Sicherungsplan: %v", err)
				continue
			}
			items, err := m.backups.inventory()
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("Sicherungsverzeichnis: %v", err)
				continue
			}
			if dueToday(plan, items, time.Now()) {
				m.enqueue(true)
			}
		case auto := <-m.jobs:
			backupCtx, cancel := context.WithTimeout(ctx, 6*time.Hour)
			id, err := m.backups.create(backupCtx, key, time.Now(), auto)
			cancel()
			problem := ""
			if err != nil {
				problem = "Sicherung fehlgeschlagen. Speicherplatz, PostgreSQL-Client und Dienstprotokoll prüfen."
				log.Printf("Datensicherung: %v", err)
				if auto {
					retry = time.Now().Add(30 * time.Minute)
				}
			} else {
				log.Printf("Sicherung %s erstellt", id)
				keep := 3
				if auto {
					keep = 7
				}
				if err = m.backups.prune(auto, keep); err != nil {
					log.Printf("Bereinigung der Sicherungen: %v", err)
					problem = "Sicherung erstellt. Bereinigung fehlgeschlagen."
				}
			}
			m.mu.Lock()
			m.running = false
			m.problem = problem
			m.mu.Unlock()
		}
	}
}

func (m *systemMonitor) run(ctx context.Context, key []byte) {
	done := make(chan struct{})
	go func() { defer close(done); m.runBackups(ctx, key) }()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	previous := m.sample("")
	for {
		select {
		case <-ctx.Done():
			<-done
			return
		case <-ticker.C:
			previous = m.sample(previous)
		}
	}
}

var releaseRevision string

func buildVersion() string {
	if len(releaseRevision) == 40 {
		return releaseRevision[:12]
	}
	if releaseRevision != "" {
		return "Lokaler Build"
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 12 {
				return setting.Value[:12]
			}
		}
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
	}
	return "Entwicklungsversion"
}

func (m *systemMonitor) status(w http.ResponseWriter, r *http.Request) {
	var stats json.RawMessage
	if err := m.db.QueryRowContext(r.Context(), diagnosticsQuery).Scan(&stats); err != nil {
		fail(w, err)
		return
	}
	plan, err := m.plan(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	now := time.Now()
	m.mu.Lock()
	points := slices.Clone(m.points)
	busy, problem := m.running, m.problem
	m.mu.Unlock()
	var list []backupRecord
	var free *uint64
	if m.backups.dir != "" {
		list, err = m.backups.inventory()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			problem = "Sicherungsverzeichnis nicht lesbar."
		}
		var fs syscall.Statfs_t
		if syscall.Statfs(m.backups.dir, &fs) == nil {
			value := fs.Bavail * uint64(fs.Bsize)
			free = &value
		}
	}
	zone, _ := now.Zone()
	reply(w, map[string]any{
		"version": buildVersion(), "go": runtime.Version(), "uptime": int(time.Since(m.started).Seconds()),
		"zone": zone, "stats": stats, "history": points,
		"tasks": map[string]any{
			"ping": m.ping.status(now, 15*time.Second), "sensors": m.sensors.status(now, 15*time.Second),
			"alerts": m.alerts.status(now, 30*time.Second), "mail": m.mail.status(now, 45*time.Second),
			"archive": m.archive.status(now, 3*time.Minute),
		},
		"backup": map[string]any{"configured": m.backups.dir != "", "plan": plan, "running": busy, "items": list, "problem": problem, "free": free},
	})
}
