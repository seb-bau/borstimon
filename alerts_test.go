package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAlertLimits(t *testing.T) {
	warning, critical := 30.0, 7.0
	rule := alertRule{Metric: "certificate", Enabled: true, Below: true, Warning: &warning, Critical: &critical, Count: 2}
	if err := rule.validate(); err != nil {
		t.Fatal(err)
	}
	var state alertState
	for _, tc := range []struct {
		value float64
		want  int
	}{{30, 0}, {31, 0}, {28, 0}, {15, 1}, {7, 2}, {6, 2}, {20, 1}, {32, 0}} {
		level, reason := rule.evaluate(alertPoint{}, &tc.value)
		state = rule.advance(state, level, reason)
		if state.Level != tc.want {
			t.Fatal(tc, state)
		}
	}
	rule.Below = false
	if rule.validate() == nil {
		t.Fatal("Reihenfolge der Grenzwerte")
	}
	p := alertPoint{kind: "traffic", value: &warning, secondary: &critical}
	if *p.metrics()["outgoing"] != 7e-6 {
		t.Fatal("Bandbreite")
	}
	for _, p := range []alertPoint{{kind: "ssh_service", status: 2}, {kind: "traffic", status: 2}, {kind: "content", problem: "Text fehlt"}} {
		if level, _ := p.statusLevel(); level != 2 {
			t.Fatal(p)
		}
	}
	if level, _ := (alertPoint{kind: "traffic"}).statusLevel(); level != -1 {
		t.Fatal("Fehlender Messwert")
	}
	if _, err := mailAddresses("a@example.org\r\nBcc: extra@example.org"); err == nil {
		t.Fatal("Header akzeptiert")
	}
}

func TestAlertPipeline(t *testing.T) {
	dsn := os.Getenv("BORSTIMON_TEST_DSN")
	if dsn == "" {
		t.Skip("BORSTIMON_TEST_DSN fehlt")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	ns := fmt.Sprintf("alerts_test_%d", time.Now().UnixNano())
	exec("CREATE SCHEMA " + ns)
	defer exec("DROP SCHEMA " + ns + " CASCADE")
	exec("SET search_path TO " + ns)
	exec(schema)
	key := make([]byte, 32)
	app := routes(db, "prototype", key)
	cookie := testAdmin(t, db)
	service := sensorEngine{db, key}
	ctx := context.Background()
	call := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8787/api/"+path, strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	check := func(sql string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(sql).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: %d statt %d (%v)", sql, got, want, err)
		}
	}
	call("POST", "devices", `{"name":"Server","address":"127.0.0.1","group":"Linux"}`, 200)
	rule := `{"Scope":"g:Linux","Metric":"cpu","Enabled":true,"Warning":80,"Critical":95,"Count":2,"Recovery":true,"Recipients":"group@example.test"}`
	call("PUT", "alerts/rules", strings.Replace(rule, "95", "130", 1), 400)
	call("PUT", "alerts/rules", rule, 204)
	call("POST", "devices", `{"name":"Neu","address":"127.0.0.1","group":"Linux"}`, 200)
	exec(`INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s) VALUES(2,'ssh_cpu','all','CPU',60)`)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	smtp := fmt.Sprintf(`{"Config":{"Host":"127.0.0.1","Port":%d,"Mode":"tls","User":"demo","From":"bot@example.test","Recipients":"ops@example.test","Enabled":true},"Password":"secret-test"}`, port)
	call("PUT", "alerts/mail", smtp, 204)
	call("PUT", "alerts/mail", strings.Replace(smtp, "secret-test", "", 1), 204)
	if strings.Contains(call("GET", "alerts", "", 200), "secret-test") {
		t.Fatal("Passwort in API")
	}
	check("SELECT count(*) FROM alert_mail WHERE position('secret-test'::bytea in secret)>0", 0)
	measure := func(values ...float64) {
		t.Helper()
		for _, v := range values {
			if err := service.save(ctx, sensorJob{id: 1}, reading{at: time.Now(), in: &v}); err != nil {
				t.Fatal(err)
			}
		}
		if n, err := service.evaluateAlerts(ctx); err != nil || n != len(values) {
			t.Fatal(n, err)
		}
	}
	measure(80)
	check("SELECT count(*) FROM alert_events", 0)
	exec(schema)
	measure(85, 89, 93)
	check("SELECT count(*) FROM alert_events WHERE level=1 AND recipients='group@example.test'", 1)
	call("PUT", "alerts/rules", rule, 204)
	measure(84)
	check("SELECT count(*) FROM alert_events", 1)
	if sent, err := service.sendNext(ctx); !sent || err != nil {
		t.Fatal(sent, err)
	}
	check("SELECT count(*) FROM alert_events WHERE delivery='pending' AND attempts=1 AND error<>''", 1)
	if sent, err := service.sendNext(ctx); sent || err != nil {
		t.Fatal(sent, err)
	}
	measure(95, 99)
	check("SELECT count(*) FROM alert_events WHERE level=2", 1)
	start := time.Now().Add(-time.Minute)
	window, _ := json.Marshal(map[string]any{"Title": "Wartung", "Scope": "g:Linux", "Starts": start, "Ends": start.Add(time.Hour)})
	call("POST", "alerts/windows", string(window), 204)
	measure(25, 34)
	check("SELECT count(*) FROM alert_events", 2)
	if sent, err := service.sendNext(ctx); sent || err != nil {
		t.Fatal(sent, err)
	}
	call("DELETE", "alerts/windows/1", "", 204)
	measure(25, 22)
	check("SELECT count(*) FROM alert_events WHERE level=0", 1)
	check("SELECT count(*) FROM alert_states", 0)
	call("PUT", "alerts/rules", `{"Scope":"d:2","Metric":"cpu","Enabled":false,"Count":1}`, 204)
	measure(99, 99)
	check("SELECT count(*) FROM alert_events", 3)
	call("DELETE", "alerts/rules", `{"Scope":"d:2","Metric":"cpu"}`, 204)
	measure(97, 97)
	check("SELECT count(*) FROM alert_events", 4)
	call("DELETE", "devices/2", "", 204)
	check("SELECT count(*) FROM alert_states", 0)
	call("DELETE", "devices/1", "", 204)
	check("SELECT count(*) FROM alert_rules WHERE scope='g:Linux'", 0)
}
