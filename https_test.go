package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testWebStorage(t *testing.T, db *sql.DB, call func(string, string, string, int) string) {
	t.Helper()
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	body := fmt.Sprintf(`{"kind":"certificate","interval":60,"config":{"port":%d,"warning":30,"critical":7}}`, server.Listener.Addr().(*net.TCPAddr).Port)
	call("POST", "/1/https", `{"kind":"content","interval":60,"config":{"port":443,"path":"//other","expected":"x"}}`, 400)
	preview := call("POST", "/1/https/test", body, 200)
	if !strings.Contains(preview, "expires") {
		t.Fatal(preview)
	}
	call("POST", "/1/https", body, 200)
	call("POST", "/1/https", body, 409)
	engine := sensorEngine{db: db}
	poll := func(batch int64) {
		t.Helper()
		if err := engine.pollDevice(context.Background(), 1, batch); err != nil {
			t.Fatal(err)
		}
	}
	poll(0)
	poll(-1)
	poll(1)
	var history struct{ Points []struct{ Incoming *float64 } }
	getHistory := func() {
		t.Helper()
		response := call("GET", "/1/history?hours=1&sensor=1", "", 200)
		if err := json.Unmarshal([]byte(response), &history); err != nil || len(history.Points) == 0 || history.Points[0].Incoming == nil {
			t.Fatal(response, err)
		}
	}
	getHistory()
	call("PUT", "/1/https/1", strings.Replace(body, "30", "45", 1), 200)
	poll(1)
	var inventory []struct {
		Sensors []struct {
			WebConfig webConfig
			WebResult webResult
		}
	}
	response := call("GET", "", "", 200)
	if err := json.Unmarshal([]byte(response), &inventory); err != nil || len(inventory) != 1 || len(inventory[0].Sensors) != 1 {
		t.Fatal(response, err)
	}
	sensor := inventory[0].Sensors[0]
	if sensor.WebConfig.Warning != 45 || sensor.WebResult.Expires == nil {
		t.Fatal(response)
	}
	getHistory()
	call("DELETE", "/1/sensors/1", "", 200)
}

func TestWebTargets(t *testing.T) {
	for _, path := range []string{"https://example.org/", "//example.org/path", "/\\example", "/?a=b#secret", "/line\nbreak", "no-leading-slash", "/%zz", strings.Repeat("x", 1025)} {
		c := webConfig{Port: 443, Path: path, Expected: "test"}
		if c.validate("content", "example.org") == nil {
			t.Fatal(path)
		}
	}
	for _, c := range []webConfig{{Port: 443, Host: "user@host", Expected: "x"}, {Port: 443, Expected: " "}, {Expected: "x"}} {
		if c.validate("content", "example.org") == nil {
			t.Fatal(c)
		}
	}
	c := webConfig{Port: 443, Expected: "ok", Path: "/status?x=1"}
	if c.validate("content", "::1") != nil || c.target() != "https://[::1]/status?x=1" {
		t.Fatal(c)
	}
	c.Warning, c.Critical = 7, 7
	if c.validate("certificate", "localhost") == nil {
		t.Fatal("Identische Schwellen akzeptiert")
	}
}

func TestWebThresholds(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		days            int
		warning, failed bool
	}{
		{31, false, false}, {30, true, false}, {8, true, false}, {7, false, true}, {0, false, true}, {-1, false, true},
	} {
		cert := &x509.Certificate{NotAfter: now.Add(time.Duration(tc.days) * 24 * time.Hour)}
		got := certificateReading(cert, now, webConfig{Warning: 30, Critical: 7}, nil)
		if got.in == nil || *got.in != float64(tc.days) || got.web.Warning != tc.warning || (got.problem != "") != tc.failed {
			t.Fatal(tc, got)
		}
	}
}

func TestWebConnection(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.TLS.ServerName != "example.com" || !strings.HasPrefix(r.Host, "example.com:") {
			t.Error("Servername fehlt", r.Host, r.TLS.ServerName)
		}
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, "/ok", 302)
		case "/outside":
			http.Redirect(w, r, "https://other.invalid/", 302)
		case "/plain":
			http.Redirect(w, r, "http://"+r.Host+"/ok", 302)
		case "/loop":
			http.Redirect(w, r, "/loop", 302)
		case "/error":
			http.Error(w, "Betriebsbereit", 503)
		case "/large":
			io.WriteString(w, strings.Repeat("a", maxWebBody+1))
		case "/wait":
			<-r.Context().Done()
		default:
			fmt.Fprint(w, "Die Seite ist Betriebsbereit.")
		}
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	c := webConfig{Host: "example.com", Port: uint16(server.Listener.Addr().(*net.TCPAddr).Port), Warning: 30, Critical: 7}
	ctx := context.Background()
	run := func(kind string) reading { return measureWeb(ctx, "127.0.0.1", kind, c, roots) }
	cert := run("certificate")
	if cert.problem != "" || cert.in == nil || *cert.in <= 0 || !cert.web.Expires.Equal(server.Certificate().NotAfter) || calls.Load() != 0 {
		t.Fatal(cert)
	}
	c.Host = "wrong.invalid"
	if bad := run("certificate"); bad.in == nil || !strings.Contains(bad.problem, "Servername") {
		t.Fatal(bad)
	}
	c.Host = "example.com"
	c.Path, c.Expected = "/ok", "Betriebsbereit"
	if bad := measureWeb(ctx, "127.0.0.1", "content", c, x509.NewCertPool()); bad.problem == "" || bad.in != nil || calls.Load() != 0 {
		t.Fatal(bad)
	}
	for _, tc := range []struct {
		path           string
		code, requests int
		message        string
	}{
		{"/ok", 200, 1, ""}, {"/start", 200, 2, ""}, {"/error", 503, 1, "503"}, {"/outside", 302, 1, "Weiterleitung"},
		{"/plain", 302, 1, "Weiterleitung"}, {"/loop", 302, 6, "Weiterleitung"}, {"/large", 200, 1, "2 MiB"},
	} {
		calls.Store(0)
		c.Path = tc.path
		got := run("content")
		if got.in == nil || *got.in <= 0 || got.web.Code != tc.code || int(calls.Load()) != tc.requests || !strings.Contains(got.problem, tc.message) {
			t.Fatal(tc, got, calls.Load())
		}
		if tc.message == "" && (got.problem != "" || got.web.Matched == nil || !*got.web.Matched) {
			t.Fatal(tc, got)
		}
	}
	c.Expected, c.Path = "betriebsbereit", "/ok"
	if missing := run("content"); missing.problem == "" || missing.web.Matched == nil || *missing.web.Matched {
		t.Fatal(missing)
	}
	c.Path = "/wait"
	deadline, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	timeout := measureWeb(deadline, "127.0.0.1", "content", c, roots)
	if !errors.Is(deadline.Err(), context.DeadlineExceeded) || timeout.in != nil || !strings.Contains(timeout.problem, "Zeitüberschreitung") {
		t.Fatal(timeout)
	}
}
