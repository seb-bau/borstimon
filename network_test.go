package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	dns "golang.org/x/net/dns/dnsmessage"
)

func testDNS(t *testing.T) uint16 {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	socket, err := net.ListenPacket("udp4", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { socket.Close() })
	reply := func(query []byte, udp bool) []byte {
		var m dns.Message
		if m.Unpack(query) != nil || len(m.Questions) != 1 {
			return nil
		}
		q := m.Questions[0]
		m.Response = true
		alias := dns.MustNewName("backend.test.")
		header := dns.ResourceHeader{Name: alias, Class: dns.ClassINET}
		switch q.Name.String() {
		case "missing.test.":
			m.RCode = dns.RCodeNameError
		case "wrong.test.":
			m.ID++
		case "empty.test.":
		case "localhost.":
			if udp {
				m.Truncated = true
				break
			}
			fallthrough
		default:
			if q.Type == dns.TypeAAAA {
				m.Answers = []dns.Resource{{Header: header, Body: &dns.AAAAResource{AAAA: [16]byte{0x20, 1, 0xd, 0xb8, 15: 1}}}}
			} else {
				m.Answers = []dns.Resource{
					{Header: header, Body: &dns.AResource{A: [4]byte{192, 0, 2, 1}}},
					{Header: header, Body: &dns.AResource{A: [4]byte{192, 0, 2, 2}}},
				}
			}
			if q.Name.String() != "unrelated.test." {
				m.Answers = append(m.Answers, dns.Resource{Header: dns.ResourceHeader{Name: q.Name, Class: dns.ClassINET}, Body: &dns.CNAMEResource{CNAME: alias}})
			}
		}
		data, _ := m.Pack()
		return data
	}
	go func() {
		buf := make([]byte, 1024)
		for {
			n, remote, err := socket.ReadFrom(buf)
			if err != nil {
				return
			}
			socket.WriteTo(reply(buf[:n], true), remote)
		}
	}()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			var length uint16
			if binary.Read(conn, binary.BigEndian, &length) == nil {
				data := make([]byte, length)
				if _, err = io.ReadFull(conn, data); err == nil {
					data = reply(data, false)
					conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...))
				}
			}
			conn.Close()
		}
	}()
	return uint16(listener.Addr().(*net.TCPAddr).Port)
}

func TestDNSAnswers(t *testing.T) {
	port := testDNS(t)
	for _, tc := range []struct{ name, record, expected, answer, problem string }{
		{"LocalHost.", "A", "192.0.2.2", "192.0.2.1, 192.0.2.2", ""},
		{"test.local", "AAAA", "2001:0db8::1", "2001:db8::1", ""},
		{"test.local", "A", "192.0.2.3", "192.0.2.1, 192.0.2.2", "fehlt"},
		{"missing.test", "A", "", "", "NXDOMAIN"},
		{"empty.test", "A", "", "", "keine passende"},
		{"unrelated.test", "A", "", "", "keine passende"},
		{"wrong.test", "A", "", "", "Ungültige"},
	} {
		r := measureNetwork(context.Background(), "127.0.0.1", "dns", networkConfig{Port: port, Name: tc.name, Record: tc.record, Expected: tc.expected})
		if r.answer != tc.answer || (tc.problem == "") != (r.problem == "") || !strings.Contains(r.problem, tc.problem) || (r.in == nil) != (tc.answer == "") {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
}

func TestNetworkValidation(t *testing.T) {
	for _, c := range []networkConfig{
		{}, {Port: 53, Name: "test.local", Record: "TXT"}, {Port: 53, Name: "bad..", Record: "A"}, {Port: 53, Name: "::1", Record: "AAAA"},
		{Port: 53, Name: "example.test", Record: "A", Expected: "::1"}, {Port: 53, Name: "example.test", Record: "AAAA", Expected: "192.0.2.1"},
	} {
		if c.validate("dns") == nil || c.validate("tcp") == nil {
			t.Fatal(c)
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	if r := measureNetwork(context.Background(), "127.0.0.1", "tcp", networkConfig{Port: port}); r.problem == "" || r.in != nil {
		t.Fatal(r)
	}
}

func TestNetworkSensors(t *testing.T) {
	d := newDeviceTest(t)
	port := testDNS(t)
	s := sensorEngine{db: d.db, key: make([]byte, 32)}
	ctx := context.Background()
	d.call("POST", "", `{"name":"Resolver","address":"127.0.0.1","group":"LAN"}`, 200)
	const path = "/1/network"
	tcp := fmt.Sprintf(`{"kind":"tcp","interval":30,"config":{"port":%d}}`, port)
	query := fmt.Sprintf(`{"kind":"dns","interval":60,"config":{"port":%d,"name":"host.test","record":"A","expected":"192.0.2.5"}}`, port)
	d.call("POST", path, strings.Replace(query, "host.test", "", 1), 400)
	d.call("POST", path, strings.Replace(tcp, "30,", "1,", 1), 400)
	for _, body := range []string{tcp, query} {
		d.call("POST", path+"/test", body, 200)
		d.count("snmp_samples", 0)
		d.call("POST", path, body, 200)
	}
	d.call("POST", path, query, 409)
	d.exec(schema)
	poll := func(id int64) {
		t.Helper()
		if err := s.pollDevice(ctx, 1, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.evaluateAlerts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	apiTest(t, d.app, d.admin, "PUT", "alerts/rules", `{"Scope":"g:LAN","Metric":"tcp","Enabled":true,"Count":1,"Warning":0}`, 204)
	poll(1)
	poll(2)
	d.count("alert_states WHERE level=1 AND source=1", 1)
	d.count("alert_states WHERE level=2 AND source=2", 1)
	d.count("availability_spans WHERE state='down' AND source=2", 1)
	d.count("snmp_samples WHERE incoming>=0", 2)
	if !strings.Contains(d.call("GET", "", "", 200), "192.0.2.1, 192.0.2.2") {
		t.Fatal("DNS-Adressen fehlen")
	}
	d.call("PUT", path+"/2", strings.Replace(query, "host.test", "new.test", 1), 409)
	d.call("PUT", path+"/2", strings.Replace(query, "192.0.2.5", "192.0.2.2", 1), 200)
	poll(2)
	d.count("alert_states WHERE source=2", 0)
	d.count("snmp_samples WHERE sensor_id=2 AND problem=''", 1)
	d.call("GET", "/1/history?sensor=2&hours=1", "", 200)
	d.call("PUT", "/1", `{"name":"Resolver","address":"127.0.0.1","group":"DNS"}`, 200)
	d.count("snmp_sensors WHERE NOT paused", 2)
	d.call("POST", "/1/clone", `{"name":"Kopie","address":"127.0.0.2","group":"LAN"}`, 200)
	d.count("snmp_sensors WHERE device_id=2 AND paused AND network_config IS NOT NULL AND last_answer IS NULL", 2)
	d.exec("UPDATE accounts SET admin=false")
	d.call("POST", path+"/test", query, 403)
	d.call("POST", path, tcp, 403)
}

func TestNetworkTemplate(t *testing.T) {
	d := newDeviceTest(t)
	d.call("POST", "", `{"name":"Resolver","address":"127.0.0.1","group":"LAN"}`, 200)
	const body = `{"name":"Test","sensors":[{"kind":"tcp","network":{"port":443},"interval":60},{"kind":"dns","network":{"port":53,"record":"AAAA","name":"Server.test."},"interval":60}]}`
	apiTest(t, d.app, d.admin, "POST", "templates", strings.Replace(body, "AAAA", "INVALID", 1), 400)
	apiTest(t, d.app, d.admin, "POST", "templates", body, 200)
	for range 2 {
		d.call("POST", "/1/template", `{"template":1,"revision":1,"address":"127.0.0.1","group":"LAN"}`, 200)
	}
	d.count("snmp_sensors WHERE network_config IS NOT NULL", 2)
	d.count("snmp_sensors WHERE network_config->>'name'='server.test'", 1)
}
