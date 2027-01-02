package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	snmp "github.com/gosnmp/gosnmp"
)

func TestSNMPAccess(t *testing.T) {
	s := sensorEngine{key: make([]byte, 32)}
	ctx := context.Background()
	a := snmpAccess{Version: "3", Port: 161, User: "monitor", Auth: "SHA256", AuthPassword: "test-authentication", Privacy: "AES", PrivacyPassword: "test-encryption", Context: "LAN"}
	for _, entry := range []snmpAccess{a, {Version: "2c", Port: 161, Community: "legacy"}} {
		encrypted, err := s.sealAccess(entry, "group:Test")
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.openAccess(entry.Version, entry.Port, encrypted, "group:Test")
		if err != nil || got != entry {
			t.Fatal("Zugang konnte nicht geladen werden", err)
		}
		if _, err = s.openAccess(entry.Version, entry.Port, encrypted, "1"); err == nil {
			t.Fatal("Falscher Geltungsbereich")
		}
	}
	for _, invalid := range []func(*snmpAccess){
		func(c *snmpAccess) { c.Auth = "invalid" }, func(c *snmpAccess) { c.Version = "2c" }, func(c *snmpAccess) { c.User = "" }, func(c *snmpAccess) { c.Community = "test" },
		func(c *snmpAccess) { c.PrivacyPassword = "short" }, func(c *snmpAccess) { c.Privacy = "none" }, func(c *snmpAccess) { c.Context = strings.Repeat("x", 33) },
	} {
		c := a
		invalid(&c)
		if c.validate() == nil {
			t.Error("Ungültige Einstellungen akzeptiert")
		}
	}
	session := &snmp.GoSNMP{Version: snmp.Version3, MsgFlags: snmp.AuthPriv}
	if validResponse(session, &snmp.SnmpPacket{Version: snmp.Version3, PDUType: snmp.GetResponse, MsgFlags: snmp.AuthNoPriv}) {
		t.Fatal("Abweichende Sicherheitsstufe")
	}
	a.Privacy, a.PrivacyPassword = "none", ""
	client, err := a.connect(ctx, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.MsgFlags&snmp.AuthPriv != snmp.AuthNoPriv || client.ContextName != "LAN" {
		t.Fatal("Falscher Sicherheitsmodus")
	}
}

func TestSNMPv3Agent(t *testing.T) {
	d := newDeviceTest(t)
	binary, err := exec.LookPath("snmpd")
	if err != nil {
		binary = "/usr/sbin/snmpd"
		if _, err = os.Stat(binary); err != nil {
			t.Skip("Net-SNMP fehlt")
		}
	}
	dir := t.TempDir()
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.LocalAddr().(*net.UDPAddr).Port
	listener.Close()
	config := filepath.Join(dir, "snmpd.conf")
	settings := fmt.Sprintf("agentaddress udp:127.0.0.1:%d\ncreateUser testReader SHA-256 \"example-auth-17\" AES \"example-priv-17\"\nrouser testReader priv\nrocommunity legacy 127.0.0.1\n", port)
	settings += `override .1.0.8802.1.1.2.1.3.3.0 octet_str core
override .1.0.8802.1.1.2.1.3.7.1.3.21 octet_str eth2
override .1.0.8802.1.1.2.1.4.1.1.4.123.21.1 integer 4
override .1.0.8802.1.1.2.1.4.1.1.5.123.21.1 octet_str 0x010203040506
override .1.0.8802.1.1.2.1.4.1.1.7.123.21.1 octet_str eth1
override .1.0.8802.1.1.2.1.4.1.1.9.123.21.1 octet_str gateway
override .1.0.8802.1.1.2.1.4.2.1.3.123.21.1.1.4.192.0.2.1 integer 2
`
	if err = os.WriteFile(config, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-f", "-Lo", "-C", "-c", config, "-p", filepath.Join(dir, "pid"))
	cmd.Env = append(os.Environ(), "MIBS=", "SNMP_PERSISTENT_DIR="+dir)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	time.Sleep(time.Second)
	d.exec("INSERT INTO devices(name,address,group_name) VALUES('Router','127.0.0.1','LAN')")
	body := fmt.Sprintf(`{"version":"3","port":%d,"user":"testReader","auth":"SHA256","authPassword":"example-auth-17","privacy":"AES","privacyPassword":"example-priv-17"}`, port)
	d.call("PUT", "/1/group-snmp", body, 204)
	d.call("PUT", "/1/snmp", fmt.Sprintf(`{"port":%d,"community":"legacy"}`, port), 204)
	if !strings.Contains(strings.ReplaceAll(d.call("GET", "", "", 200), " ", ""), `"snmpVersion":"2c"`) {
		t.Fatal("Vorrang des Gerätezugangs")
	}
	checkNeighbors := func() {
		result := d.call("POST", "/1/lldp", "{}", 200)
		for _, expected := range []string{`"name":"core"`, `"local":"eth2"`, `"remote":"eth1"`, `"name":"gateway"`, "192.0.2.1", "4:010203040506"} {
			if !strings.Contains(result, expected) {
				t.Fatal(result)
			}
		}
	}
	checkNeighbors()
	d.call("DELETE", "/1/snmp", "", 204)
	checkNeighbors()
	d.exec(schema)
	view := d.call("GET", "", "", 200)
	if strings.Contains(view, "testReader") || strings.Contains(view, "example-") || !strings.Contains(strings.ReplaceAll(view, " ", ""), `"snmpVersion":"3"`) {
		t.Fatal("Zugangsdaten oder Version in der Geräteansicht prüfen")
	}
	if !strings.Contains(d.call("GET", "/1/snmp/browse?root=1.3.6.1.2.1.1", "", 200), "sysUpTime") {
		t.Fatal("SNMP-Browser")
	}
	d.call("POST", "/1/sensors", `{"kind":"oid","targets":["1.3.6.1.2.1.1.3.0"],"interval":60}`, 200)
	s := sensorEngine{db: d.db, key: make([]byte, 32)}
	if err = s.pollDevice(context.Background(), 1, 0); err != nil {
		t.Fatal(err)
	}
	d.count("snmp_samples WHERE incoming>0 AND problem=''", 1)
	d.call("PUT", "/1/snmp", strings.Replace(body, "example-auth-17", "wrong-example", 1), 502)
	d.count("snmp_devices", 0)
}
