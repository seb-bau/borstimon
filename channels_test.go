package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeChannel func(*http.Request) (*http.Response, error)

func (f fakeChannel) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestChannelFormats(t *testing.T) {
	msg := notification{id: 24, level: 2, incident: 7, stage: 2, notice: "escalation", title: "Router", reason: "Keine Antwort", happened: time.Now()}
	for _, kind := range []string{"teams", "telegram", "webhook"} {
		target := channelTarget{URL: "https://service.test/hook?access=secret"}
		if kind == "telegram" {
			target = channelTarget{Token: "123:secret", Chat: "-12003"}
		}
		if kind == "webhook" {
			target.Token = "secret"
		}
		c := alertChannel{Kind: kind, Target: target}
		if !target.valid(kind) {
			t.Fatal(kind)
		}
		var calls int
		test := fakeChannel(func(r *http.Request) (*http.Response, error) {
			calls++
			raw, err := io.ReadAll(r.Body)
			var data map[string]any
			if err != nil || json.Unmarshal(raw, &data) != nil || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || strings.Contains(string(raw), "secret") {
				t.Fatal(kind)
			}
			switch kind {
			case "teams":
				if data["type"] != "message" || !strings.Contains(string(raw), "application/vnd.microsoft.card.adaptive") || !strings.Contains(string(raw), "Eskalationsstufe 2") {
					t.Fatal(string(raw))
				}
			case "telegram":
				if r.URL.String() != "https://api.telegram.org/bot123:secret/sendMessage" || data["chat_id"] != "-12003" || !strings.Contains(data["text"].(string), "Keine Antwort") {
					t.Fatal(kind)
				}
			case "webhook":
				if r.Header.Get("Authorization") != "Bearer secret" || data["incident_id"] != float64(7) || data["event"] != "escalation" || data["event_id"] != float64(24) {
					t.Fatal(data)
				}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
		})
		if err := c.post(context.Background(), msg, test); err != nil || calls != 1 {
			t.Fatal(err, calls)
		}
		broken := fakeChannel(func(r *http.Request) (*http.Response, error) { return nil, errors.New(r.URL.String()) })
		if err := c.post(context.Background(), msg, broken); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	}
	telegram := alertChannel{Kind: "telegram", Target: channelTarget{Token: "123:secret", Chat: "123"}}
	denied := fakeChannel(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":false,"description":"secret"}`))}, nil
	})
	if err := telegram.post(context.Background(), msg, denied); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
}

func TestChannelSettings(t *testing.T) {
	d := newDeviceTest(t)
	const path = "alerts/channels"
	const login = `{"username":"view","password":"test-password-view"}`
	apiTest(t, d.app, d.admin, "POST", "users", login, 204)
	viewer := apiTest(t, d.app, nil, "POST", "session", login, 200).Result().Cookies()[0]
	apiTest(t, d.app, viewer, "PUT", path, "{}", 403)
	apiTest(t, d.app, viewer, "POST", path+"/1/test", "{}", 403)
	apiTest(t, d.app, viewer, "DELETE", path, "{}", 403)
	put := func(body string, want int) { t.Helper(); apiTest(t, d.app, d.admin, "PUT", path, body, want) }
	const channel = `{"name":"Dienst","kind":"webhook","enabled":true,"target":{"url":"https://hook.test/private-path","token":"hidden-token"}}`
	for _, url := range []string{"http://test", "https://user:pw@target", "https://test:99999", "https://example.test#fragment", "/path"} {
		put(strings.Replace(channel, "https://hook.test/private-path", url, 1), 400)
	}
	put(`{"name":"Bot","kind":"telegram","target":{"token":"123:secret/other","chat":"abc"}}`, 400)
	put(channel, 204)
	put(channel, 409)
	put(`{"id":1,"name":"Dienst neu","kind":"webhook","enabled":true}`, 204)
	data := apiTest(t, d.app, d.admin, "GET", "alerts", "", 200).Body.String()
	if strings.Contains(data, "hidden-token") || strings.Contains(data, "private-path") || !strings.Contains(data, "Dienst neu") {
		t.Fatal(data)
	}
	d.count("alert_channels WHERE position('hidden-token'::bytea in secret)>0 OR position('private-path'::bytea in secret)>0", 0)
	s := sensorEngine{db: d.db, key: make([]byte, 32)}
	c, err := s.readChannel(context.Background(), 1, 0)
	if err != nil || c.Target.Token != "hidden-token" {
		t.Fatal(err)
	}
	apiTest(t, d.app, d.admin, "DELETE", path, `{"id":1}`, 204)
	d.count("alert_channels", 0)
}

func TestChannelDelivery(t *testing.T) {
	d := newDeviceTest(t)
	s := sensorEngine{db: d.db, key: make([]byte, 32)}
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("Location", "/private-path")
			w.WriteHeader(307)
		case 2:
			w.WriteHeader(202)
		default:
			t.Error("Unerwartete Weiterleitung")
		}
	}))
	defer server.Close()
	for i, kind := range []string{"teams", "webhook"} {
		body := fmt.Sprintf(`{"name":"Ziel %d","kind":"%s","enabled":true,"target":{"url":"%s/private-path"}}`, i, kind, server.URL)
		apiTest(t, d.app, d.admin, "PUT", "alerts/channels", body, 204)
	}
	apiTest(t, d.app, d.admin, "PUT", "alerts/rules", `{"Scope":"*","Metric":"status","Enabled":true,"Count":1,"NoMail":true,"Channels":[1,2]}`, 204)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Host','h.test','LAN');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 INSERT INTO alert_inputs(ping_id,measured,problem) VALUES(1,now(),'Fehler')`)
	ctx := context.Background()
	if _, err := s.evaluateAlerts(ctx); err != nil {
		t.Fatal(err)
	}
	d.count("alert_events WHERE delivery='pending'", 2)
	if err := s.saveMail(ctx, mailSettings{Mode: "tls", Host: "mail.test", Port: 465, From: "mail@example.test", Recipients: "ops@example.test"}, ""); err != nil {
		t.Fatal(err)
	}
	d.count("alert_events WHERE delivery='pending'", 2)
	for _, kind := range []string{"teams", "webhook"} {
		if sent, err := s.sendNextFor(ctx, kind, server.Client().Transport); err != nil || !sent {
			t.Fatal(sent, err)
		}
	}
	d.count("alert_events WHERE channel_id=1 AND attempts=1 AND delivery='pending' AND error LIKE '%307%' AND next_try>now()", 1)
	d.count("alert_events WHERE channel_id=2 AND delivery='sent'", 1)
	apiTest(t, d.app, d.admin, "PUT", "alerts/channels", `{"ID":1,"Name":"Teams","Kind":"teams","Enabled":false}`, 204)
	d.count("alert_events WHERE channel_id=1 AND delivery='cancelled'", 1)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}
