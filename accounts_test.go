package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("BORSTIMON_TEST_DSN")
	if dsn == "" {
		t.Skip("BORSTIMON_TEST_DSN fehlt")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	name := fmt.Sprintf("access_test_%d", time.Now().UnixNano())
	t.Cleanup(func() { db.Exec("DROP SCHEMA " + name + " CASCADE"); db.Close() })
	if _, err = db.Exec("CREATE SCHEMA " + name + "; SET search_path TO " + name + ";" + schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func apiTest(t *testing.T, app http.Handler, cookie *http.Cookie, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://127.0.0.1:8787/api/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	return w
}

func testAdmin(t *testing.T, db *sql.DB) *http.Cookie {
	t.Helper()
	salt, key, err := newPassword("private-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO accounts(username,admin,salt,digest) VALUES('admin',true,$1,$2)", salt, key); err != nil {
		t.Fatal(err)
	}
	w := apiTest(t, routes(db, "prototype", nil), nil, "POST", "session", `{"username":"admin","password":"private-test-password"}`, 200)
	return w.Result().Cookies()[0]
}

func TestAccounts(t *testing.T) {
	db := testDB(t)
	app := routes(db, "prototype", nil)
	call := func(cookie *http.Cookie, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return apiTest(t, app, cookie, method, path, body, want)
	}
	call(nil, "GET", "health", "", 204)
	call(nil, "GET", "devices", "", 401)
	call(nil, "POST", "users", `{}`, 401)
	admin := testAdmin(t, db)
	if !admin.HttpOnly || admin.SameSite != http.SameSiteStrictMode || admin.MaxAge != 43200 {
		t.Fatal("Cookie")
	}
	call(admin, "DELETE", "users", `{"username":"admin"}`, 409)
	call(admin, "PUT", "users", `{"username":"admin","admin":false}`, 409)
	call(admin, "POST", "users", `{"username":"view","password":"short"}`, 400)
	const login = `{"username":"view","password":"test-password-view"}`
	call(admin, "POST", "users", login, 204)
	call(admin, "POST", "users", login, 409)
	viewer := call(nil, "POST", "session", login, 200).Result().Cookies()[0]
	call(viewer, "GET", "devices", "", 200)
	call(viewer, "GET", "devices/1/history?hours=1", "", 200)
	for _, path := range []string{"devices/1/snmp/browse", "devices/1/ssh/resources", "users", "alerts", "alerts/incidents/1", "alerts/schedules"} {
		call(viewer, "GET", path, "", 403)
	}
	call(viewer, "POST", "devices", "{}", 403)
	call(viewer, "POST", "alerts/incidents/1", "{}", 403)
	call(viewer, "PUT", "alerts/assignment", "{}", 403)
	call(viewer, "PUT", "alerts/schedules", "{}", 403)
	call(viewer, "PUT", "users", `{"username":"view","admin":true}`, 403)
	call(admin, "PUT", "users", `{"username":"view","admin":true}`, 204)
	call(viewer, "GET", "devices", "", 401)
	other := call(nil, "POST", "session", login, 200).Result().Cookies()[0]
	call(other, "GET", "users", "", 200)
	call(other, "PUT", "password", `{"current":"test-password-view","password":"changed-test-password"}`, 204)
	call(other, "GET", "session", "", 401)
	call(nil, "POST", "session", login, 401)
	updated := call(nil, "POST", "session", `{"username":"view","password":"changed-test-password"}`, 200).Result().Cookies()[0]
	call(admin, "DELETE", "users", `{"username":"view"}`, 204)
	call(updated, "GET", "session", "", 401)
	call(admin, "DELETE", "session", "", 204)
	call(admin, "GET", "devices", "", 401)
}
