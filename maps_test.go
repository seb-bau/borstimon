package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNetworkMaps(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Switch','s.test','Büro'),('Server','a.test','Büro'),('Router','r.test','Büro');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60),(2,60);
 INSERT INTO snmp_sensors(device_id,interval_s,kind,target,label) VALUES(1,60,'traffic','4','eth0'),(3,60,'traffic','3','eth1'),(1,60,'cpu','all','CPU')`)
	call := func(method, path, data string, status int) string {
		return apiTest(t, d.app, d.admin, method, "maps"+path, data, status).Body.String()
	}
	const edges = `{"a":2,"b":1,"port_a":"ens1","port_b":"eth0","sensor":1,"lldp":true}`
	const create = `{"name":"Büro","nodes":[{"device":1,"x":5,"y":0},{"device":2,"x":-330,"y":44}],"links":[` + edges + `]}`
	call("POST", "", create, 200)
	call("POST", "", strings.Replace(create, "Büro", "Zweite", 1), 200)
	d.exec(schema)
	var maps []networkMap
	if err := json.Unmarshal([]byte(call("GET", "", "", 200)), &maps); err != nil || len(maps) != 2 || len(maps[0].Links) != 1 || maps[0].Links[0].PortA != "eth0" || maps[0].Nodes[1].X != -330 {
		t.Fatal(maps, err)
	}
	update := strings.Replace(create, `"name"`, `"revision":1,"name"`, 1)
	for _, bad := range []string{
		strings.Replace(update, `"a":2`, `"a":1`, 1), strings.Replace(update, `"a":2`, `"a":3`, 1),
		strings.Replace(update, `"device":2`, `"device":1`, 1),
		strings.Replace(update, edges, edges+`,{"a":1,"b":2,"port_a":"eth0","port_b":"ens1"}`, 1)} {
		call("PUT", "/1", bad, 400)
	}
	for _, bad := range []string{`"sensor":2`, `"sensor":3`, `"sensor":4`} {
		call("PUT", "/1", strings.Replace(update, `"sensor":1`, bad, 1), 409)
	}
	d.count("map_links", 2)
	call("PUT", "/1", update, 200)
	call("PUT", "/1", update, 409)
	call("DELETE", "/1", `{"revision":1}`, 409)
	const dep = `{"revision":2,"parent":1,"child":2,"source":-1,"confirm":true}`
	call("POST", "/1/dependency", strings.Replace(dep, "true", "false", 1), 400)
	call("POST", "/1/dependency", strings.Replace(dep, "-1", "-2", 1), 409)
	call("POST", "/1/dependency", dep, 204)
	call("POST", "/1/dependency", dep, 409)
	call("POST", "/1/dependency", `{"revision":2,"parent":2,"child":1,"source":-2,"confirm":true}`, 400)
	d.count("device_dependencies WHERE device_id=2 AND ping_id=1", 1)
	call("DELETE", "/1", `{"revision":2}`, 200)
	d.count("devices", 3)
	d.count("map_nodes", 2)
	d.count("map_links", 1)
	d.count("device_dependencies", 1)
	d.call("POST", "/1/lldp", "{}", 400)
	d.exec("UPDATE accounts SET admin=false")
	call("GET", "", "", 200)
	call("POST", "", create, 403)
	call("PUT", "/2", update, 403)
	call("DELETE", "/2", `{"revision":1}`, 403)
	call("POST", "/2/dependency", dep, 403)
	d.call("POST", "/1/lldp", "{}", 403)
	d.exec("DELETE FROM snmp_sensors WHERE id=1")
	d.count("map_links WHERE sensor IS NULL", 1)
	d.exec("DELETE FROM devices WHERE id=2")
	d.count("map_nodes", 1)
	d.count("map_links", 0)
}

func TestLLDPAddress(t *testing.T) {
	for _, parts := range [][]uint32{nil, {2, 4, 10, 0, 0, 1}, {1, 4, 10, 256, 1, 1}, {1, 4, 169, 254, 1, 1}, {1, 4, 1, 2}} {
		if neighborAddress(parts) != "" {
			t.Fatal(parts)
		}
	}
	if neighborAddress([]uint32{2, 16, 32, 1, 13, 184, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5}) != "2001:db8::5" {
		t.Fatal("IPv6")
	}
}
