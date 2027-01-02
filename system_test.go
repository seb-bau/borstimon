package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSystemAccessAndQueue(t *testing.T) {
	d := newDeviceTest(t)
	monitor := newMonitor(d.db, backupStore{dir: t.TempDir(), state: t.TempDir(), dsn: "password=hidden"})
	d.app = monitoredRoutes(d.db, "prototype", nil, monitor)
	monitor.ping.beat(nil)
	monitor.sample("")
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('A','localhost','Test'),('B','localhost','Test');
 INSERT INTO ping_sensors(device_id,interval_s,next_run,paused) VALUES(1,60,now()-interval '2 minutes',false),(2,30,now()-interval '5 minutes',true);
 INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s,busy_until) VALUES(1,'cpu','all','CPU',60,now()+interval '20 seconds')`)
	apiTest(t, d.app, nil, "GET", "system", "", 401)
	result := apiTest(t, d.app, d.admin, "GET", "system", "", 200)
	var data struct {
		Stats  struct{ Active, Paused, Busy, Waiting, Delay int }
		Backup struct{ Plan backupPlan }
	}
	if err := json.Unmarshal(result.Body.Bytes(), &data); err != nil || data.Stats.Active != 2 || data.Stats.Paused != 1 || data.Stats.Busy != 1 || data.Stats.Waiting != 1 || data.Stats.Delay < 120 || data.Stats.Delay >= 200 || data.Backup.Plan.Time != "03:00" || strings.Contains(result.Body.String(), "hidden") {
		t.Fatal(err, result.Body.String())
	}
	apiTest(t, d.app, d.admin, "PUT", "system/plan", `{"time":"24:00","enabled":true}`, 400)
	apiTest(t, d.app, d.admin, "PUT", "system/plan", `{"time":"02:17","enabled":false}`, 204)
	plan, err := monitor.plan(t.Context())
	if err != nil || plan.Enabled || plan.Time != "02:17" {
		t.Fatal(plan, err)
	}
	apiTest(t, d.app, d.admin, "POST", "system/backup", "{}", 204)
	apiTest(t, d.app, d.admin, "POST", "system/backup", "{}", 409)
	d.exec("UPDATE accounts SET admin=false")
	apiTest(t, d.app, d.admin, "GET", "system", "", 403)
	apiTest(t, d.app, d.admin, "PUT", "system/plan", "{}", 403)
	apiTest(t, d.app, d.admin, "POST", "system/backup", "{}", 403)
}

func TestDailySchedule(t *testing.T) {
	now := time.Date(2027, 1, 1, 3, 0, 0, 0, time.FixedZone("MEZ", 3600))
	plan := backupPlan{true, "03:00"}
	if dueToday(plan, nil, now.Add(-time.Second)) || !dueToday(plan, nil, now.Add(time.Hour)) {
		t.Fatal("Zeitfenster")
	}
	record := backupRecord{Created: now.UTC(), Automatic: true, Complete: true}
	if dueToday(plan, []backupRecord{record}, now) || !dueToday(plan, []backupRecord{record}, now.AddDate(0, 0, 1)) {
		t.Fatal("Tageswechsel")
	}
	record.Automatic = false
	if !dueToday(plan, []backupRecord{record}, now) {
		t.Fatal("Manuelle Sicherung verdrängt Zeitplan")
	}
	plan.Enabled = false
	if dueToday(plan, nil, now) {
		t.Fatal("Deaktivierter Zeitplan")
	}
}

func TestBackupRestore(t *testing.T) {
	if os.Getenv("BORSTIMON_TEST_BACKUP") != "1" {
		t.Skip("BORSTIMON_TEST_BACKUP=1 zum Test mit temporären Datenbanken setzen")
	}
	dsn := os.Getenv("BORSTIMON_TEST_DSN")
	if dsn == "" {
		t.Skip("BORSTIMON_TEST_DSN fehlt")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	prefix := fmt.Sprintf("bm_test_%d", time.Now().UnixNano())
	source, target := prefix+"_source", prefix+"_target"
	for _, name := range []string{source, target} {
		if _, err = admin.Exec("CREATE DATABASE " + name); err != nil {
			t.Fatal(err)
		}
		defer admin.Exec("DROP DATABASE " + name)
	}
	root := t.TempDir()
	store := backupStore{filepath.Join(root, "backups"), filepath.Join(root, "state"), dsn + " dbname=" + source}
	t.Setenv("BORSTIMON_DHCP_LEASES", "/test/leases")
	db, err := sql.Open("postgres", store.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	testAdmin(t, db)
	key, err := loadKey(store.state)
	if err != nil {
		t.Fatal(err)
	}
	box, err := (sensorEngine{db, key}).cipher()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO snmp_groups VALUES('Test',161,$1)", box.Seal(nil, nil, []byte("example"), []byte("group:Test"))); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO devices(name,address,group_name) VALUES('Quelle','localhost','Test');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,30);
 INSERT INTO ping_samples(sensor_id,loss,problem) VALUES(1,0,'');
 INSERT INTO alert_events(happened,device_id,source,rule_id,title,reason,level,recipients,delivery)
 VALUES(now(),1,-1,1,'Alarm','Fehler',2,'','pending')`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	id, err := store.create(ctx, key, now, true)
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.inventory()
	if err != nil || len(list) != 1 || !list[0].Complete {
		t.Fatal(err, list)
	}
	dst := filepath.Join(root, "recovered")
	if err = store.restore(ctx, id, source, dst); err == nil {
		t.Fatal("Quelle zugelassen")
	}
	if err = store.restore(ctx, id, target, root); err == nil {
		t.Fatal("Vorhandener Ordner zugelassen")
	}
	if err = store.restore(ctx, id, target, dst); err != nil {
		t.Fatal(err)
	}
	if err = store.restore(ctx, id, target, dst+"-again"); err == nil {
		t.Fatal("Bestehende Datenbank zugelassen")
	}
	restored, err := sql.Open("postgres", dsn+" dbname="+target)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	copy := deviceTest{t: t, db: restored}
	copy.count("devices WHERE name='Quelle'", 1)
	copy.count("ping_samples", 1)
	copy.count("sessions", 0)
	copy.count("alert_events WHERE delivery='cancelled'", 1)
	var encrypted []byte
	if err = restored.QueryRow("SELECT secret FROM snmp_groups WHERE group_name='Test'").Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	recovered, err := os.ReadFile(filepath.Join(dst, "snmp.key"))
	if err != nil || !bytes.Equal(recovered, key) {
		t.Fatal("Falscher Schlüssel")
	}
	cipher, err := (sensorEngine{restored, recovered}).cipher()
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := cipher.Open(nil, nil, encrypted, []byte("group:Test")); err != nil || string(plain) != "example" {
		t.Fatal("Zugang konnte nicht gelesen werden")
	}
	env, err := os.ReadFile(filepath.Join(dst, "environment.json"))
	if err != nil || !bytes.Contains(env, []byte("/test/leases")) {
		t.Fatal("Konfiguration fehlt")
	}
	second, err := store.create(ctx, key, now.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.prune(true, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(store.private(id)); !os.IsNotExist(err) {
		t.Fatal("Alter Schlüssel noch vorhanden")
	}
	if _, err = store.verify("../" + second); err == nil {
		t.Fatal("Ungültige Kennung akzeptiert")
	}
	if err = os.WriteFile(filepath.Join(store.dir, second, "database.dump"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.verify(second); err == nil {
		t.Fatal("Defektes Archiv akzeptiert")
	}
	if err = os.WriteFile(store.private(second), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.verify(second); err == nil || !strings.Contains(err.Error(), "Schlüssel") {
		t.Fatal("Defekter Schlüssel akzeptiert")
	}
}
