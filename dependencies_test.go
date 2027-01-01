package main

import (
	"context"
	"strings"
	"testing"
)

func TestDependencies(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(schema)
	d.call("POST", "", `{"name":"Switch","address":"switch.test","group":"A"}`, 200)
	d.call("PUT", "/1/ping", `{"interval":30}`, 200)
	d.call("POST", "", `{"name":"Host","address":"host.test","group":"A","dependency":-1}`, 200)
	d.exec(`INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s) VALUES(2,'traffic','1','Port',60)`)
	d.call("POST", "", `{"name":"VM","address":"vm.test","group":"A","dependency":1}`, 200)
	d.call("PUT", "/3/ping", `{"interval":30}`, 200)
	for _, dep := range []string{"-2", "-1", "1", "42"} {
		d.call("PUT", "/1", `{"name":"Failed","address":"switch.test","group":"A","dependency":`+dep+"}", 409)
	}
	d.count("devices WHERE name='Failed'", 0)
	service := sensorEngine{d.db, make([]byte, 32)}
	ctx := context.Background()
	evaluate := func() {
		t.Helper()
		if _, err := service.evaluateAlerts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	d.exec(`INSERT INTO ping_samples(sensor_id,loss,problem) VALUES(1,0,'');
 INSERT INTO snmp_samples(sensor_id,measured_at,status,problem) VALUES(1,clock_timestamp(),1,'');
 INSERT INTO alert_inputs(ping_id,measured,problem) VALUES(2,clock_timestamp(),'Timeout')`)
	evaluate()
	d.count("alert_inputs", 1)
	d.exec(`INSERT INTO ping_samples(sensor_id,loss,problem) VALUES(1,100,'Timeout');
 INSERT INTO alert_inputs(ping_id,measured,problem) VALUES(1,clock_timestamp(),'Timeout')`)
	evaluate()
	d.count("alert_inputs", 0)
	d.count("alert_events", 1)
	d.count("alert_events WHERE device_id=1", 1)
	d.count("dependency_status WHERE blocker=1", 2)
	body := d.call("GET", "", "", 200)
	if !strings.Contains(body, "blocker") {
		t.Fatal(body)
	}
	d.exec(`INSERT INTO alert_events(happened,device_id,source,rule_id,title,reason,level,recipients,delivery)
 VALUES(now(),3,-2,1,'VM','Fehler',2,'','pending')`)
	if sent, err := service.sendNext(ctx); err != nil || sent {
		t.Fatal(sent, err)
	}
	d.count("alert_events WHERE delivery='cancelled'", 1)
	d.exec(`INSERT INTO alert_inputs(ping_id,measured,problem) VALUES(2,clock_timestamp(),'Timeout');
 INSERT INTO ping_samples(sensor_id,loss,problem) VALUES(1,0,'');
 INSERT INTO snmp_samples(sensor_id,measured_at,status,problem) VALUES(1,clock_timestamp(),1,'')`)
	evaluate()
	d.count("dependency_status WHERE blocker IS NOT NULL", 0)
	d.count("alert_events WHERE device_id=3 AND delivery='off'", 1)
	d.exec(`INSERT INTO snmp_samples(sensor_id,measured_at,status,problem) VALUES(1,clock_timestamp(),2,'')`)
	d.count("dependency_status WHERE blocker=2", 1)
	d.exec("UPDATE snmp_sensors SET paused=true")
	d.count("dependency_status WHERE blocker IS NOT NULL", 0)
	d.call("DELETE", "/1/ping", "", 204)
	d.count("device_dependencies", 1)
	d.call("DELETE", "/2", "", 204)
	d.count("device_dependencies", 0)
}
