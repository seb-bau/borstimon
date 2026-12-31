package main

import (
	"bytes"
	"testing"
	"time"

	snmp "github.com/gosnmp/gosnmp"
)

func TestTraffic(t *testing.T) {
	start := time.Unix(1000, 0)
	job := sensorJob{kind: "traffic", target: "4", label: "eth0", speed: 1000000000}
	data := values{
		uptime:       {Type: snmp.TimeTicks, Value: uint32(8000)},
		ifX + "1.4":  {Type: snmp.OctetString, Value: []byte("eth0")},
		ifX + "19.4": {Type: snmp.TimeTicks, Value: uint32(7)},
		ifX + "6.4":  {Type: snmp.Counter64, Value: uint64(1 << 63)},
		ifX + "10.4": {Type: snmp.Counter64, Value: uint64(123)},
	}
	data[ifTable+"14.4"] = snmp.SnmpPDU{Type: snmp.Counter32, Value: uint32(7)}
	first := job.sample(data, start)
	if first.in != nil || first.problem != "" || first.baseline == nil {
		t.Fatal(first)
	}
	job.previous = first.baseline
	data[ifX+"6.4"] = snmp.SnmpPDU{Type: snmp.Counter64, Value: uint64(1<<63 + 500)}
	data[ifX+"10.4"] = snmp.SnmpPDU{Type: snmp.Counter64, Value: uint64(1123)}
	after := start.Add(2 * time.Second)
	data[ifTable+"14.4"] = snmp.SnmpPDU{Type: snmp.Counter32, Value: uint32(11)}
	sample := job.sample(data, after)
	if sample.events[0] == nil || *sample.events[0] != 2 || sample.events[1] != nil {
		t.Fatal("Fehlerraten", sample)
	}
	if sample.in == nil || *sample.in != 2000 || *sample.out != 4000 {
		t.Fatal(sample)
	}
	for oid, change := range (values{
		uptime:       {Type: snmp.TimeTicks, Value: uint32(3)},
		ifX + "19.4": {Type: snmp.TimeTicks, Value: uint32(9)},
		ifX + "6.4":  {Type: snmp.Counter64, Value: uint64(0)},
		ifX + "1.4":  {Type: snmp.OctetString, Value: []byte("eth1")},
	}) {
		original := data[oid]
		data[oid] = change
		got := job.sample(data, after)
		if got.in != nil || got.out != nil {
			t.Errorf("falsche Spitze bei %s", oid)
		}
		data[oid] = original
	}
	delete(data, ifX+"6.4")
	data[ifTable+"10.4"] = snmp.SnmpPDU{Type: snmp.Counter32, Value: uint32(25)}
	data[ifTable+"16.4"] = snmp.SnmpPDU{Type: snmp.Counter32, Value: uint32(50)}
	job.previous = &counters{At: start, In: 1<<32 - 25, Discontinuity: 7}
	sample = job.sample(data, after)
	if sample.in == nil || *sample.in != 200 {
		t.Fatal(sample)
	}
	if got := job.sample(data, start.Add(time.Minute)); got.in != nil || got.problem == "" {
		t.Fatal("Mehrfachüberlauf nicht erkannt")
	}
}

type fakeAgent struct{ packet *snmp.SnmpPacket }

func (f fakeAgent) Get([]string) (*snmp.SnmpPacket, error)                    { return f.packet, nil }
func (f fakeAgent) GetBulk([]string, uint8, uint32) (*snmp.SnmpPacket, error) { return f.packet, nil }

func TestBrowser(t *testing.T) {
	for _, oid := range []string{"", "1.3.6..2", "1.3.01", "1.3.4294967296", "1.3.bad"} {
		if oidParts(oid) != nil {
			t.Fatal(oid)
		}
	}
	client := fakeAgent{&snmp.SnmpPacket{Variables: []snmp.SnmpPDU{
		{Name: "." + uptime, Type: snmp.TimeTicks, Value: uint32(42)},
		{Name: "." + mib + "10.1", Type: snmp.Integer, Value: 1},
	}}}
	rows, next, err := browse(client, mib+"1", "", false)
	if err != nil || next != "" || len(rows) != 1 || !rows[0].Numeric || rows[0].Value != "42" || rows[0].Name != "sysUpTime" {
		t.Fatal(rows, next, err)
	}
	if _, _, err = browse(client, mib+"1", uptime, false); err == nil {
		t.Fatal("Wiederholung akzeptiert")
	}
	rows, next, err = browse(client, uptime, "", true)
	if err != nil || next != "" || len(rows) != 1 {
		t.Fatal(rows, next, err)
	}
}

func TestCommunityStorage(t *testing.T) {
	dir := t.TempDir()
	key, err := loadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	box, err := (sensorEngine{key: key}).cipher()
	if err != nil {
		t.Fatal(err)
	}
	original := []byte("test-community")
	data := box.Seal(nil, nil, original, []byte("5"))
	if bytes.Contains(data, original) {
		t.Fatal("Community im Klartext")
	}
	other, err := loadKey(dir)
	if err != nil || !bytes.Equal(key, other) {
		t.Fatal("Schlüsselwechsel", err)
	}
	if _, err := box.Open(nil, nil, data, []byte("6")); err == nil {
		t.Fatal("Fremdes Gerät akzeptiert")
	}
	plain, err := box.Open(nil, nil, data, []byte("5"))
	if err != nil || !bytes.Equal(plain, original) {
		t.Fatal(err)
	}
}
