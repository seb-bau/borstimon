package main

import (
	"context"
	"strings"
	"testing"
)

func TestScheduleBoundaries(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO sensor_schedules(name,days,starts,ends,zone) VALUES
 ('Büro','{1,2,3,4,5}',480,1080,'Europe/Berlin'),
 ('Nacht','{7}',1320,360,'UTC'),
 ('Sonntag','{7}',0,0,'Europe/Berlin'),
 ('Zeitwechsel','{7}',120,180,'Europe/Berlin')`)
	for _, tc := range []struct {
		id     int
		at     string
		active bool
	}{
		{1, "2027-01-04 06:59Z", false}, {1, "2027-01-04 07:00Z", true}, {1, "2027-01-04 17:00Z", false},
		{1, "2027-07-05 06:00Z", true}, {1, "2027-07-04 09:00Z", false},
		{2, "2027-01-03 02:00Z", false}, {2, "2027-01-03 22:00Z", true}, {2, "2027-01-04 05:59Z", true}, {2, "2027-01-04 06:00Z", false},
		{3, "2027-01-02 23:00Z", true}, {3, "2027-01-03 23:00Z", false},
		{4, "2027-03-28 01:00Z", false}, {4, "2027-10-31 00:30Z", true}, {4, "2027-10-31 01:30Z", true},
	} {
		var active bool
		if err := d.db.QueryRow("SELECT schedule_active($1,$2)", tc.id, tc.at).Scan(&active); err != nil || active != tc.active {
			t.Fatal(tc, active, err)
		}
	}
}

func TestSensorSchedules(t *testing.T) {
	d := newDeviceTest(t)
	ctx := context.Background()
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Router','r.test','LAN');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 INSERT INTO snmp_sensors(device_id,interval_s,kind,target,label) VALUES(1,60,'traffic','1','Port')`)
	call := func(method, path, body string, want int) string {
		t.Helper()
		return apiTest(t, d.app, d.admin, method, "alerts/"+path, body, want).Body.String()
	}
	const body = `{"name":"Büro","zone":"Europe/Berlin","days":[1,2,3,4,5],"starts":480,"ends":1080}`
	for _, bad := range []string{"[]", "[1,1]", "[0]", "[8]"} {
		call("PUT", "schedules", strings.Replace(body, "[1,2,3,4,5]", bad, 1), 400)
	}
	call("PUT", "schedules", body, 200)
	call("PUT", "schedules", body, 409)
	call("PUT", "assignment", `{"source":1,"id":2}`, 404)
	call("PUT", "assignment", `{"source":1,"id":1}`, 204)
	call("PUT", "assignment", `{"source":-1,"id":1}`, 204)
	call("DELETE", "schedules", `{"id":1}`, 409)
	if !strings.Contains(call("GET", "schedules", "", 200), "Büro") {
		t.Fatal("Wochenplan fehlt")
	}
	d.exec(`UPDATE sensor_schedules SET days=ARRAY[(extract(isodow FROM now() AT TIME ZONE zone)::int+2)%7+1];
 INSERT INTO alert_states(ping_id,rule_id,level,streak,reason,since) VALUES(1,1,1,1,'Verlust',now());
 INSERT INTO alert_events(happened,device_id,source,rule_id,title,reason,level,recipients,delivery)
 VALUES(now(),1,-1,1,'Ping','Verlust',1,'','pending')`)
	if strings.Count(strings.ReplaceAll(d.call("GET", "", "", 200), " ", ""), `"scheduledOff":true`) != 2 {
		t.Fatal("Anzeige der Pause")
	}
	s := sensorEngine{db: d.db}
	if sent, err := s.sendNext(ctx); sent || err != nil {
		t.Fatal(sent, err)
	}
	if strings.Contains(apiTest(t, d.app, d.admin, "GET", "alerts", "", 200).Body.String(), `"since"`) {
		t.Fatal("Alarm außerhalb des Zeitplans")
	}
	e := engine{db: d.db}
	if jobs, err := e.claim(ctx, 1); len(jobs) != 0 || err != nil {
		t.Fatal(jobs, err)
	}
	if err := s.pollDevice(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	d.count("snmp_sensors WHERE generation=1", 1)
	d.exec("UPDATE snmp_sensors SET paused=true")
	call("PUT", "schedules", `{"id":1,"name":"Immer","zone":"UTC","days":[1,2,3,4,5,6,7],"starts":0,"ends":0}`, 200)
	if jobs, err := e.claim(ctx, 1); len(jobs) != 1 || err != nil {
		t.Fatal(jobs, err)
	}
	d.count("snmp_sensors WHERE paused AND generation=2", 1)
	call("PUT", "assignment", `{"source":1,"id":0}`, 204)
	call("PUT", "assignment", `{"source":-1,"id":0}`, 204)
	call("DELETE", "schedules", `{"id":1}`, 204)
	d.count("snmp_sensors WHERE paused AND schedule_id IS NULL", 1)
}
