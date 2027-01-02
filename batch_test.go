package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func (d deviceTest) batch(path, body string, want int) string {
	d.t.Helper()
	method := "PUT"
	if path == "csv" {
		method = "POST"
	}
	return apiTest(d.t, d.app, d.admin, method, "batch/"+path, body, want).Body.String()
}

func TestBatchSensors(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Server','a.test','A'),('Switch','b.test','B');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60),(2,30);
 INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s,baseline) VALUES(1,'traffic','1','LAN',60,'{}');
 INSERT INTO sensor_schedules(name,days,starts,ends,zone) VALUES('Woche','{1,2,3,4,5}',0,0,'UTC');
 INSERT INTO alert_inputs(ping_id,measured,problem) VALUES(1,now(),'Fehler');
 INSERT INTO alert_states(ping_id,rule_id,level,streak,reason,since) VALUES(1,1,2,1,'Problem',now());
 INSERT INTO alert_states(sensor_id,rule_id,level,streak,reason,since) VALUES(1,1,0,1,'Problem',now());
 INSERT INTO snmp_samples(sensor_id,measured_at,problem) VALUES(1,now(),'');`)
	for _, bad := range []string{`{}`, `{"sources":[1]}`, `{"sources":[0],"paused":true}`, `{"sources":[1,1],"interval":30}`, `{"sources":[1],"interval":32}`, `{"sources":[-1],"schedule":-1}`} {
		d.batch("sensors", bad, 400)
	}
	d.batch("sensors", `{"sources":[1,-1,88],"paused":true}`, 409)
	d.batch("sensors", `{"sources":[1,-1],"schedule":13}`, 409)
	d.count("snmp_sensors WHERE NOT paused AND baseline IS NOT NULL", 1)
	const payload = `{"sources":[1,-1],"paused":true,"interval":300,"schedule":1}`
	if got := d.batch("sensors", payload, 200); !strings.Contains(got, `"changed":2`) {
		t.Fatal(got)
	}
	if got := d.batch("sensors", payload, 200); !strings.Contains(got, `"changed":0`) {
		t.Fatal(got)
	}
	d.count("alert_inputs", 0)
	d.count("alert_states WHERE level=0", 0)
	d.count("alert_states WHERE level=2", 1)
	d.count("ping_sensors WHERE NOT paused AND interval_s=30 AND generation=0", 1)
	d.count("snmp_sensors WHERE paused AND interval_s=300 AND schedule_id=1 AND generation=1 AND baseline IS NULL", 1)
	d.count("snmp_samples", 1)
	d.batch("sensors", `{"sources":[-1],"paused":false}`, 200)
	d.count("ping_sensors WHERE NOT paused AND interval_s=300 AND schedule_id=1", 1)
	d.batch("sensors", `{"sources":[1],"schedule":0}`, 200)
	d.count("snmp_sensors WHERE paused AND interval_s=300 AND schedule_id IS NULL", 1)
}

func TestBatchMove(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Eins','1.test','A'),('Zwei','2.test','A'),('Drei','3.test','B');
 INSERT INTO snmp_groups VALUES('A',161,'secret');
 INSERT INTO snmp_devices VALUES(2,161,'private');
 INSERT INTO alert_windows(scope,title,starts,ends) VALUES('g:A','Fenster',now(),now()+interval '1 hour');
 INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s) SELECT id,'traffic','1','Port',60 FROM devices;
 INSERT INTO snmp_samples(sensor_id,measured_at,problem) VALUES(1,now(),'');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60),(2,30),(3,60);`)
	const payload = `{"group":"B","devices":[{"id":1,"group":"A","address":"1.test"},{"id":2,"group":"A","address":"2.test"}],"emptyGroups":["A"]}`
	d.batch("devices", strings.Replace(payload, "2.test", "other.test", 1), 409)
	d.batch("devices", strings.Replace(payload, `["A"]`, "[]", 1), 409)
	d.count("devices WHERE group_name='A'", 2)
	d.count("snmp_groups", 1)
	d.batch("devices", payload, 200)
	d.count("devices WHERE group_name='B'", 3)
	d.count("ping_sensors WHERE generation=1", 2)
	d.count("snmp_groups", 0)
	d.count("snmp_devices", 1)
	d.count("snmp_sensors WHERE paused AND device_id=1", 1)
	d.count("snmp_sensors WHERE NOT paused", 2)
	d.count("snmp_samples", 1)
	d.count("alert_windows", 0)
	d.batch("devices", payload, 409)
}

func TestPartialClone(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Alt','a.test','A'),('Ziel','b.test','B');
 INSERT INTO sensor_schedules(name,days,starts,ends,zone) VALUES('Woche','{1}',0,0,'UTC');
 INSERT INTO ping_sensors(device_id,interval_s,schedule_id) VALUES(1,60,1),(2,30,NULL);
 INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s,schedule_id,network_config) VALUES(1,'tcp','443','TCP-Port 443',60,1,'{"port":443}');`)
	const path = "/1/clone"
	const body = `{"name":"Kopie","address":"c.test","group":"A","sources":[-1],"withoutSchedules":true}`
	d.call("POST", path, strings.Replace(body, "-1", "-2", 1), 409)
	d.count("devices", 2)
	d.call("POST", path, body, 200)
	d.count("ping_sensors WHERE paused AND schedule_id IS NULL", 1)
	d.count("snmp_sensors", 1)
	d.call("POST", path, `{"name":"Zweite","address":"d.test","group":"B","sources":[1]}`, 200)
	d.count("snmp_sensors WHERE paused AND schedule_id=1 AND network_config IS NOT NULL", 1)
	d.call("POST", path, `{"name":"Leer","address":"e.test","group":"B","sources":[]}`, 200)
	d.count("snmp_sensors", 2)
	d.count("ping_sensors", 3)
	const spec = `{"address":"b.test","group":"B","sensors":[{"kind":"ping","interval":60},{"kind":"tcp","interval":30,"network":{"port":80}}]}`
	d.call("POST", "/2/template", strings.Replace(spec, "80", "0", 1), 400)
	d.call("POST", "/2/template", spec, 200)
	d.call("POST", "/2/template", spec, 200)
	d.count("ping_sensors WHERE device_id=2 AND NOT paused AND interval_s=30", 1)
	d.count("snmp_sensors WHERE device_id=2 AND paused AND target='80'", 1)
	d.count("device_templates WHERE id>0", 0)
}

func TestInventoryCSV(t *testing.T) {
	d := newDeviceTest(t)
	d.exec("INSERT INTO devices(name,address,group_name) VALUES('Eins','DEVICE.test.','Alt'),('IP','2001:db8::1','Alt')")
	const preview = `{"csv":"\ufeffAdresse;Name;Gruppe\r\ndevice.TEST;Eins;Neu\r\n2001:db8:0::1;IP;Neu\r\n::ffff:192.0.2.1;\"Büro; West\";\r\n192.0.2.1;Doppelt;A\r\nbad..test;Ungültig;A\r\nneu.test;Neu;Gruppe\r\nfalsch;Spalten","group":"Standard"}`
	var rows []importRow
	if err := json.Unmarshal([]byte(d.batch("csv", preview, 200)), &rows); err != nil || len(rows) != 7 {
		t.Fatal(err, rows)
	}
	if !rows[0].Existing || !rows[1].Existing || rows[2].Name != "Büro; West" || rows[2].Group != "Standard" || rows[2].Line != 4 || rows[3].Problem == "" || rows[4].Problem == "" || rows[6].Problem == "" {
		t.Fatal(rows)
	}
	d.count("devices", 2)
	apply := func(lines string) string { return strings.TrimSuffix(preview, "}") + `,"lines":` + lines + "}" }
	for _, lines := range []string{"[]", "[4,4]", "[4,5]", "[4,8]", "[4,99]"} {
		d.batch("csv", apply(lines), 400)
	}
	d.count("devices", 2)
	d.call("POST", "", `{"name":"Neu","address":"neu.test","group":"B"}`, 200)
	d.batch("csv", apply("[4,7]"), 200)
	d.count("devices WHERE name='Büro; West' AND group_name='Standard'", 1)
	if result := d.batch("csv", apply("[4,7]"), 200); strings.TrimSpace(result) != "[]" {
		t.Fatal(result)
	}
	d.count("devices", 4)
	d.count("devices WHERE group_name='Alt'", 2)
	d.batch("csv", `{"csv":"Name,Address\n\"Router, oben\",r.test","group":"A","lines":[2]}`, 200)
	d.count("devices WHERE name='Router, oben'", 1)
	for _, input := range []string{"name;name\na;b", "name;adresse;passwort\na;b;test", "Name,Adresse\n\"nicht geschlossen", "Name,Adresse\n" + strings.Repeat("a,b\n", 1001)} {
		if _, err := parseInventory(input, "Test"); err == nil {
			t.Fatal("Ungültige CSV akzeptiert")
		}
	}
	d.exec("UPDATE accounts SET admin=false")
	d.batch("csv", preview, 403)
	d.batch("sensors", "{}", 403)
	d.batch("devices", "{}", 403)
	d.call("POST", "/2/clone", "{}", 403)
	d.call("POST", "/2/template", "{}", 403)
}
