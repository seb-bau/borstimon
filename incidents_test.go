package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestIncidentLifecycle(t *testing.T) {
	d := newDeviceTest(t)
	s := sensorEngine{db: d.db, key: make([]byte, 32)}
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Router','r.test','LAN');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 UPDATE alert_mail SET config=config || '{"Enabled":true,"Recipients":"ops@example.test"}'`)
	measure := func(loss int, problem string) {
		t.Helper()
		if _, err := d.db.Exec(`INSERT INTO alert_inputs(ping_id,measured,value,secondary,problem) VALUES(1,now(),10,$1,$2)`, loss, problem); err != nil {
			t.Fatal(err)
		}
		if n, err := s.evaluateAlerts(context.Background()); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	measure(20, "")
	d.exec(schema)
	const path = "alerts/incidents/1"
	post := func(body string, want int) { t.Helper(); apiTest(t, d.app, d.admin, "POST", path, body, want) }
	post(`{"level":1,"action":"comment","comment":"  "}`, 400)
	post(`{"level":1,"action":"comment","comment":"x","author":"other"}`, 400)
	post(fmt.Sprintf(`{"level":1,"action":"comment","comment":%q}`, strings.Repeat("ü", 1001)), 400)
	post(`{"level":1,"action":"comment","comment":"<b>Prüfung</b>"}`, 204)
	post(`{"level":1,"action":"assign","assignee":"missing"}`, 400)
	post(`{"level":1,"action":"assign","assignee":"admin"}`, 204)
	const ack = `{"level":1,"action":"acknowledge","comment":"In Arbeit"}`
	post(ack, 204)
	post(ack, 409)
	d.count("alert_events WHERE incident_id=1 AND delivery='cancelled'", 1)
	measure(30, "")
	d.count("alert_states WHERE incident_id=1 AND acknowledged_by='admin' AND assignee='admin'", 1)
	d.count("incident_notes WHERE author='admin'", 3)
	post(`{"level":1,"action":"reopen"}`, 204)
	d.count("alert_states WHERE acknowledged_at IS NULL", 1)
	post(ack, 204)
	measure(100, "Ausfall")
	post(ack, 409)
	d.count("alert_states WHERE incident_id=1 AND acknowledged_by IS NULL AND assignee='admin'", 1)
	d.count("alert_events WHERE incident_id=1 AND level=2 AND delivery='pending'", 1)
	post(`{"level":2,"action":"acknowledge"}`, 204)
	measure(50, "")
	d.count("alert_events WHERE incident_id=1 AND level=1 AND delivery='cancelled'", 2)
	measure(0, "")
	d.count("alert_events WHERE incident_id=1 AND level=0 AND delivery='pending'", 1)
	measure(20, "")
	post(ack, 409)
	d.count("alert_states WHERE incident_id<>1 AND acknowledged_by IS NULL AND assignee=''", 1)
	history := apiTest(t, d.app, d.admin, "GET", path, "", 200).Body.String()
	if !strings.Contains(history, "In Arbeit") || !strings.Contains(history, "escalate") {
		t.Fatal(history)
	}
	dashboard := apiTest(t, d.app, d.admin, "GET", "dashboard", "", 200).Body.String()
	if strings.Contains(dashboard, "In Arbeit") || strings.Contains(dashboard, "admin") {
		t.Fatal(dashboard)
	}
}

func TestIncidentMigration(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`ALTER TABLE alert_states DROP COLUMN incident_id, DROP COLUMN acknowledged_by, DROP COLUMN acknowledged_at, DROP COLUMN assignee;
 ALTER TABLE alert_events DROP COLUMN incident_id;
 INSERT INTO devices(name,address,group_name) VALUES('Router','r.test','LAN');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 INSERT INTO alert_states(ping_id,rule_id,level,streak,reason,since) VALUES(1,1,1,1,'Verlust',now());
 INSERT INTO alert_events(happened,device_id,source,rule_id,title,reason,level,recipients,delivery)
 VALUES(now(),1,-1,1,'Ping','Verlust',1,'','off'),(now()-interval '1 day',1,-1,1,'Ping','Alt',1,'','off');` + incidentSchema + incidentSchema)
	d.count("alert_events JOIN alert_states USING(incident_id) WHERE alert_events.reason='Verlust'", 1)
	d.count("alert_events WHERE incident_id IS NULL", 1)
}
