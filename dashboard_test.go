package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDashboard(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(schema)
	d.call("POST", "", `{"name":"Switch","address":"switch.test","group":"A/Netz"}`, 200)
	d.call("PUT", "/1/ping", `{"interval":30}`, 200)
	d.exec(`INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s) VALUES(1,'traffic','1','Uplink',60);
 INSERT INTO ping_samples(sensor_id,measured_at,avg_ms,problem) VALUES(1,now()-interval '2 hours',200,''),(1,now(),1.25,'');
 INSERT INTO snmp_samples(sensor_id,measured_at,incoming,outgoing,problem) VALUES(1,now(),50,80,'');
 INSERT INTO alert_states(ping_id,rule_id,level,streak,reason,since) SELECT 1,id,2,1,'Timeout',now() FROM alert_rules;
 UPDATE alert_mail SET config=config || '{"Recipients":"private@example.test"}'::jsonb`)
	const credentials = `{"username":"guest","password":"read-only-password"}`
	apiTest(t, d.app, d.admin, "POST", "users", credentials, 204)
	viewer := apiTest(t, d.app, nil, "POST", "session", credentials, 200).Result().Cookies()[0]
	call := func(method, path, body string, want int) string {
		t.Helper()
		return apiTest(t, d.app, viewer, method, path, body, want).Body.String()
	}
	for _, path := range []string{"dashboard", "trends?sources=1", "favorites"} {
		apiTest(t, d.app, nil, "GET", path, "", 401)
	}
	call("GET", "alerts", "", 403)
	call("PUT", "favorites", `{"source":1,"device":1}`, 400)
	call("PUT", "favorites", `{"device":55}`, 404)
	for _, body := range []string{`{"source":1}`, `{"source":-1}`, `{"device":1}`, `{"device":1}`} {
		call("PUT", "favorites", body, 204)
	}
	d.count("favorites", 3)
	data := call("GET", "dashboard", "", 200)
	if !strings.Contains(data, "Timeout") || strings.Contains(data, "private@example.test") {
		t.Fatal(data)
	}
	var admin struct{ Favorites []any }
	if err := json.Unmarshal(apiTest(t, d.app, d.admin, "GET", "dashboard", "", 200).Body.Bytes(), &admin); err != nil || len(admin.Favorites) != 0 {
		t.Fatal("Favoriten nicht getrennt", err)
	}
	call("GET", "trends?sources=0", "", 400)
	call("GET", "trends?sources="+strings.Repeat("1,", 48)+"2", "", 400)
	var trends struct{ Series map[string][][]*float64 }
	data = call("GET", "trends?sources=-1,1,1", "", 200)
	if err := json.Unmarshal([]byte(data), &trends); err != nil {
		t.Fatal(err)
	}
	ping, port := trends.Series["-1"], trends.Series["1"]
	if len(ping) != 1 || *ping[0][1] != 1.25 || ping[0][2] != nil || len(port) != 1 || *port[0][1] != 50 || *port[0][2] != 80 {
		t.Fatal(data)
	}
	call("DELETE", "favorites", `{"device":1}`, 204)
	d.count("favorites", 2)
	d.call("DELETE", "/1/ping", "", 204)
	d.count("favorites", 1)
	d.call("DELETE", "/1", "", 204)
	d.count("favorites", 0)
}
