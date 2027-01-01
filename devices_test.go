package main

import (
	"database/sql"
	"net/http"
	"testing"
)

type deviceTest struct {
	t     *testing.T
	db    *sql.DB
	app   http.Handler
	admin *http.Cookie
}

func newDeviceTest(t *testing.T) deviceTest {
	db := testDB(t)
	return deviceTest{t, db, routes(db, "prototype", make([]byte, 32)), testAdmin(t, db)}
}

func (d deviceTest) call(method, path, body string, want int) string {
	d.t.Helper()
	return apiTest(d.t, d.app, d.admin, method, "devices"+path, body, want).Body.String()
}

func (d deviceTest) exec(query string) {
	d.t.Helper()
	if _, err := d.db.Exec(query); err != nil {
		d.t.Fatal(err)
	}
}

func (d deviceTest) count(query string, want int) {
	d.t.Helper()
	var n int
	if err := d.db.QueryRow("SELECT count(*) FROM " + query).Scan(&n); err != nil || n != want {
		d.t.Fatalf("%s: %d / %d (%v)", query, n, want, err)
	}
}

func TestDeviceManagement(t *testing.T) {
	d := newDeviceTest(t)
	d.call("POST", "", `{"name":"Web","address":"a.test","group":"A"}`, 200)
	d.call("PUT", "/1/ping", `{"interval":30}`, 200)
	d.call("POST", "/1/https", `{"kind":"certificate","interval":300,"config":{"port":443,"warning":30,"critical":5}}`, 200)
	d.exec(`INSERT INTO ssh_hosts VALUES(1,22,'host');
 INSERT INTO ssh_devices VALUES(1,22,'secret');
 INSERT INTO snmp_devices VALUES(1,161,'secret');
 INSERT INTO snmp_groups VALUES('A',161,'secret'),('B',162,'other');
 INSERT INTO ping_samples(sensor_id,loss,problem) VALUES(1,0,'');
 INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s,baseline) VALUES(1,'traffic','1','Port',60,'{}');
 INSERT INTO snmp_samples(sensor_id,measured_at,problem) VALUES(2,now(),'');
 INSERT INTO alert_windows(scope,title,starts,ends) VALUES('g:A','Fenster',now(),now()+interval '1 hour')`)
	d.call("POST", "/1/clone", `{"name":"Copy","address":"b.test","group":"B"}`, 200)
	d.count("snmp_sensors WHERE device_id=2 AND paused AND baseline IS NULL", 2)
	d.count("snmp_sensors WHERE device_id=2 AND target='https://b.test'", 1)
	d.count("ping_sensors WHERE device_id=2 AND paused AND interval_s=30", 1)
	for _, table := range []string{"ssh_hosts", "ssh_devices", "snmp_devices"} {
		d.count(table+" WHERE device_id=2", 0)
	}
	d.call("PUT", "/1", `{"name":"Moved","address":"a.test","group":"B"}`, 200)
	d.count("devices WHERE id=1 AND name='Moved' AND group_name='B'", 1)
	d.count("snmp_groups WHERE group_name='A'", 0)
	d.count("alert_windows", 0)
	d.count("ssh_hosts", 1)
	d.count("snmp_sensors WHERE device_id=1 AND NOT paused AND baseline IS NULL", 2)
	d.call("PUT", "/1", `{"name":"Next","address":"c.test","group":"B"}`, 200)
	for _, table := range []string{"ssh_hosts", "ssh_devices", "snmp_devices"} {
		d.count(table, 0)
	}
	d.count("snmp_sensors WHERE device_id=1 AND paused", 2)
	d.count("snmp_sensors WHERE device_id=1 AND target='https://c.test'", 1)
	d.count("ping_samples WHERE sensor_id=1", 1)
	d.count("snmp_samples WHERE sensor_id=2", 1)
	d.count("snmp_samples", 1)
	d.call("POST", "/42/clone", `{"name":"Copy","address":"b.test","group":"B"}`, 404)
}
