package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestNeighborInventory(t *testing.T) {
	items := sightings{}
	err := items.neighbors([]byte(`[
 {"dst":"10.2.0.3","lladdr":"00:22:33:44:55:66","state":["STALE"]},
 {"dst":"10.2.0.4","lladdr":"aa:22:33:44:55:66","state":["REACHABLE"]},
 {"dst":"10.2.0.5","lladdr":"aa:22:33:44:55:66","state":["FAILED"]},
 {"dst":"192.0.2.1","lladdr":"aa:22:33:44:55:66","state":["REACHABLE"]}]`))
	if err != nil {
		t.Fatal(err)
	}
	err = items.leases(strings.NewReader(`101 00:22:33:44:55:66 10.2.0.3 nas *
0 00:22:33:44:55:77 10.2.0.4 * *
100 00:22:33:44:55:88 10.2.0.5 expired *
0 00:22:33:44:55:99 10.2.0.6 <script> *
0 ff:ff:ff:ff:ff:ff 10.2.0.7 bad *`), 100)
	nas := items[netip.MustParseAddr("10.2.0.3")]
	if err != nil || len(items) != 3 || !nas.Neighbor || !nas.Lease || nas.Name != "nas" || nas.Conflict || !items[netip.MustParseAddr("10.2.0.4")].Conflict || items[netip.MustParseAddr("10.2.0.6")].Name != "10.2.0.6" {
		t.Fatal(items, err)
	}
}

func TestDiscoveryImport(t *testing.T) {
	d := newDeviceTest(t)
	d.call("POST", "", `{"name":"Alt","address":"::ffff:10.1.0.2","group":"A"}`, 200)
	items := sightings{}
	items.observe("10.1.0.2", "00:22:33:44:55:11", "", false)
	items.observe("10.1.0.10", "00:22:33:44:55:22", "", false)
	items.observe("10.1.1.1", "00:22:33:44:55:33", "", false)
	source := discoveryService{d.db, func(context.Context) (sightings, []string) { return items, nil }}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/discovery", source.list)
	mux.HandleFunc("POST /api/discovery", source.adopt)
	app := protect(d.db, mux)
	apiTest(t, app, d.admin, "GET", "discovery?network=invalid", "", 400)
	summary := apiTest(t, app, d.admin, "GET", "discovery?summary=1", "", 200)
	if !strings.Contains(summary.Body.String(), `"count":2`) {
		t.Fatal(summary.Body.String())
	}
	result := apiTest(t, app, d.admin, "GET", "discovery?network=10.1.0.0/24", "", 200)
	var data struct{ Items []candidate }
	if err := json.Unmarshal(result.Body.Bytes(), &data); err != nil || len(data.Items) != 2 || data.Items[0].Known != "Alt" || data.Items[1].Address != "10.1.0.10" {
		t.Fatal(result.Body.String(), err)
	}
	const body = `{"group":" Büro/LAN ","items":[{"address":"10.1.0.10","mac":"00:22:33:44:55:22","name":"Server"},{"address":"10.1.0.2","mac":"00:22:33:44:55:11","name":"Duplikat"}]}`
	apiTest(t, app, d.admin, "POST", "discovery", strings.Replace(body, "55:11", "55:99", 1), 409)
	apiTest(t, app, d.admin, "POST", "discovery", strings.Replace(body, "Server", " ", 1), 400)
	d.count("devices", 1)
	apiTest(t, app, d.admin, "POST", "discovery", body, 200)
	apiTest(t, app, d.admin, "POST", "discovery", body, 200)
	d.count("devices", 2)
	d.count("devices WHERE group_name='Büro/LAN' AND name='Server'", 1)
	d.count("ping_sensors", 0)
}

func TestTemplateLifecycle(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(schema)
	d.count("device_templates", 5)
	d.call("POST", "", `{"name":"Web","address":"web.test","group":"A"}`, 200)
	d.call("PUT", "/1/ping", `{"interval":30,"paused":true}`, 200)
	call := func(method, path, body string, want int) string {
		return apiTest(t, d.app, d.admin, method, "templates"+path, body, want).Body.String()
	}
	call("DELETE", "/-1", `{"revision":1}`, 400)
	call("POST", "", `{"name":"Bad","sensors":[{"kind":"ssh_service","target":"wrong","interval":60}]}`, 400)
	call("POST", "", `{"name":"Bad","sensors":[{"kind":"ping","interval":60,"secret":"no"}]}`, 400)
	call("POST", "", `{"name":"Bad","sensors":[{"kind":"ping","interval":60},{"kind":"ping","interval":30}]}`, 400)
	const body = `{"revision":1,"name":"Eigene","sensors":[{"kind":"ping","interval":60},{"kind":"content","config":{"port":443,"path":"/ok","expected":"ok"},"interval":60},{"kind":"ssh_service","target":"nginx.service","interval":300}]}`
	call("POST", "", body, 200)
	call("POST", "", body, 409)
	call("PUT", "/1", body, 200)
	call("PUT", "/1", body, 409)
	if !strings.Contains(call("GET", "", "", 200), "nginx.service") {
		t.Fatal("Vorlage fehlt")
	}
	const apply = `{"template":1,"revision":2,"address":"web.test","group":"A"}`
	d.call("POST", "/1/template", strings.Replace(apply, "web.test", "old.test", 1), 409)
	d.call("POST", "/1/template", strings.Replace(apply, "revision\":2", "revision\":1", 1), 409)
	if got := d.call("POST", "/1/template", apply, 200); !strings.Contains(got, `"added":2`) || !strings.Contains(got, `"paused":1`) {
		t.Fatal(got)
	}
	if got := d.call("POST", "/1/template", apply, 200); !strings.Contains(got, `"existing":3`) {
		t.Fatal(got)
	}
	d.count("ping_sensors WHERE paused AND interval_s=30", 1)
	d.count("snmp_sensors WHERE target='https://web.test/ok' AND web_config->>'expected'='ok'", 1)
	d.count("snmp_sensors WHERE paused AND target='nginx.service'", 1)
	call("DELETE", "/1", `{"revision":1}`, 409)
	call("DELETE", "/1", `{"revision":2}`, 200)
	d.count("snmp_sensors", 2)
	for _, id := range []string{"-1", "-2", "-3", "-4", "-5"} {
		response := d.call("POST", "/1/template", `{"template":`+id+`,"revision":1,"address":"web.test","group":"A"}`, 200)
		if (id == "-2" || id == "-3") && !strings.Contains(response, "SNMP-Zugang") {
			t.Fatal(response)
		}
	}
	d.count("snmp_sensors WHERE paused AND starts_with(kind,'ssh_')", 4)
	d.count("snmp_sensors WHERE kind='certificate' AND NOT paused", 1)
	d.exec("UPDATE accounts SET admin=false")
	call("GET", "", "", 403)
	call("POST", "", body, 403)
	d.call("POST", "/1/template", apply, 403)
	for _, method := range []string{"GET", "POST"} {
		apiTest(t, d.app, d.admin, method, "discovery", "", 403)
	}
}

func TestTemplateMatchesByName(t *testing.T) {
	options := []portInfo{{Index: "5", Name: "LAN"}, {Index: "1", Name: "WAN", Speed: 1000}}
	spec := sensorSpec{Kind: "traffic", Target: "WAN"}
	if match, ok := matchResource(spec, options); !ok || match.Index != "1" || match.Speed != 1000 {
		t.Fatal(match)
	}
	if _, ok := matchResource(spec, append(options, options[1])); ok {
		t.Fatal("Mehrdeutige Schnittstelle")
	}
	if _, ok := matchResource(sensorSpec{Kind: "ram"}, options); ok {
		t.Fatal("Mehrdeutiger Speicher")
	}
}
