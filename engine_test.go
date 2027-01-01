package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const success = "3 packets transmitted, 3 received, 0% packet loss, time 603ms\nrtt min/avg/max/mdev = 0.010/0.125/0.320/0.095 ms\n"

func TestPing(t *testing.T) {
	full := parsePing(success)
	if full.Problem != "" || *full.Min != 0.010 || *full.Avg != 0.125 || *full.Max != 0.320 || *full.Loss != 0 {
		t.Fatal(full)
	}
	partial := parsePing(strings.Replace(success, "3 received, 0%", "2 received, 33.3333%", 1))
	if *partial.Loss < 33.3 || *partial.Loss > 33.4 || partial.Avg == nil {
		t.Fatal(partial)
	}
	down := parsePing("3 packets transmitted, 0 received, +3 errors, 100% packet loss, time 610ms")
	if down.Avg != nil || *down.Loss != 100 || down.Problem == "" {
		t.Fatal(down)
	}
	for _, output := range []string{"", "3 packets transmitted, 1 received,", "ping: socket: Operation not permitted"} {
		if sample := parsePing(output); sample.Problem == "" || sample.Avg != nil || sample.Loss != nil {
			t.Fatal(sample)
		}
	}
}

func TestTargets(t *testing.T) {
	for _, name := range []string{"127.0.0.1", "::1", "web01", "dns-1.example.org."} {
		if !validTarget(name) {
			t.Error(name)
		}
	}
	for _, name := range []string{"-f", "--help", "host;id", "host\n", "a..b", "224.0.0.1", "::", "127.1", "255.255.255.255", "x y"} {
		if validTarget(name) {
			t.Error(name)
		}
	}
}

func TestLocalPing(t *testing.T) {
	if os.Getenv("BORSTIMON_TEST_PING") != "1" {
		t.Skip("ICMP-Test mit BORSTIMON_TEST_PING=1 aktivieren")
	}
	sample := runPing(context.Background(), "127.0.0.1")
	if sample.Avg == nil || sample.Loss == nil || *sample.Loss != 0 {
		t.Fatalf("Lokaler Ping: %+v", sample)
	}
}

func TestAccess(t *testing.T) {
	handler := routes(nil, "prototype", nil)
	for _, test := range []struct{ host, origin, kind string }{
		{"example.org", "", "application/json"},
		{"localhost", "https://example.org", "application/json"},
		{"127.0.0.1", "", "text/plain"},
	} {
		req := httptest.NewRequest("POST", "/api/devices", nil)
		req.Host = test.host
		req.Header.Set("Content-Type", test.kind)
		req.Header.Set("Origin", test.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("%v: %d", test, w.Code)
		}
	}
}

func TestPostgres(t *testing.T) {
	dsn := os.Getenv("BORSTIMON_TEST_DSN")
	if dsn == "" {
		t.Skip("BORSTIMON_TEST_DSN fehlt")
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	execSQL := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	ns := fmt.Sprintf("borstimon_test_%d", time.Now().UnixNano())
	execSQL("CREATE SCHEMA " + ns)
	defer execSQL("DROP SCHEMA " + ns + " CASCADE")
	execSQL("SET search_path TO " + ns)
	execSQL(schema)
	execSQL(schema)
	handler := routes(db, "prototype", make([]byte, 32))
	cookie := testAdmin(t, db)
	call := func(method, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8787/api/devices"+path, strings.NewReader(body))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	call("POST", "", `{"name":"Test","address":"-f","group":"Gruppe"}`, 400)
	call("POST", "", `{"name":"Test","address":"127.0.0.1","group":"Gruppe"}`, 200)
	call("PUT", "/1/ping", `{"interval":-1}`, 400)
	call("PUT", "/1/ping", `{"interval":60}`, 200)
	e := engine{db, func(context.Context, string) result { return parsePing(success) }}
	claim := func(want int) job {
		t.Helper()
		jobs, err := e.claim(ctx, 64)
		if err != nil || len(jobs) != want {
			t.Fatalf("Jobs: %v, %v", jobs, err)
		}
		if want > 0 {
			return jobs[0]
		}
		return job{}
	}
	measure := func(j job) {
		t.Helper()
		if err := e.measure(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	stale := claim(1)
	claim(0)
	call("PUT", "/1/ping", `{"interval":60,"paused":true}`, 200)
	measure(stale)
	claim(0)
	call("POST", "/1/check", "", 409)
	count := func(want int) {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM ping_samples").Scan(&n); err != nil || n != want {
			t.Fatalf("Messwerte: %v, %v", n, err)
		}
	}
	count(0)
	call("PUT", "/1/ping", `{"interval":30}`, 200)
	measure(claim(1))
	count(1)
	for _, hours := range []string{"1", "24", "168"} {
		var data struct{ Points []struct{ Avg float64 } }
		body := call("GET", "/1/history?hours="+hours, "", 200)
		if err := json.Unmarshal([]byte(body), &data); err != nil || len(data.Points) != 1 || data.Points[0].Avg != .125 {
			t.Fatal(body, err)
		}
	}
	call("POST", "/1/check", "", 204)
	measure(claim(1))
	count(2)
	if !strings.Contains(call("GET", "", "", 200), "0.125") {
		t.Fatal("Mittelwert fehlt")
	}
	call("DELETE", "/1/ping", "", 204)
	count(0)
	testWebStorage(t, db, call)
	call("DELETE", "/1", "", 204)
	if call("GET", "", "", 200) != "[]" {
		t.Fatal("Gerät noch vorhanden")
	}
}
