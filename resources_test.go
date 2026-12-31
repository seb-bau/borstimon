package main

import (
	"testing"

	snmp "github.com/gosnmp/gosnmp"
)

func resourceAgent(rows ...snmp.SnmpPDU) fakeAgent {
	return fakeAgent{&snmp.SnmpPacket{Variables: rows}}
}

func TestProcessorAverage(t *testing.T) {
	client := resourceAgent(
		snmp.SnmpPDU{Name: processorLoad + ".21", Type: snmp.Integer, Value: 16},
		snmp.SnmpPDU{Name: processorLoad + ".25", Type: snmp.Integer, Value: 63},
		snmp.SnmpPDU{Name: cpuIdle, Type: snmp.Integer, Value: 80},
	)
	job := sensorJob{kind: "cpu", target: "all"}
	result := resourceSample(client, job)
	if result.in == nil || *result.in != 39.5 || result.processors == nil || *result.processors != 2 {
		t.Fatal(result)
	}
	client.packet.Variables = client.packet.Variables[2:]
	if result = resourceSample(client, job); result.in == nil || *result.in != 20 || result.processors != nil {
		t.Fatal(result)
	}
	for _, idle := range []int{101, -1} {
		client.packet.Variables[0].Value = idle
		if result = resourceSample(client, job); result.in != nil || result.problem == "" {
			t.Fatal(result)
		}
	}
	if _, err := resourceChoices(resourceAgent(), "cpu"); err == nil {
		t.Fatal("Fehlende CPU-Werte akzeptiert")
	}
}

func TestStorageUnits(t *testing.T) {
	client := resourceAgent(
		snmp.SnmpPDU{Name: storageTable + "2.31", Type: snmp.ObjectIdentifier, Value: "." + storageType + "4"},
		snmp.SnmpPDU{Name: storageTable + "3.31", Type: snmp.OctetString, Value: []byte("/")},
		snmp.SnmpPDU{Name: storageTable + "4.31", Type: snmp.Integer, Value: 4096},
		snmp.SnmpPDU{Name: storageTable + "5.31", Type: snmp.Integer, Value: 2000000000},
		snmp.SnmpPDU{Name: storageTable + "6.31", Type: snmp.Integer, Value: 500000000},
	)
	job := sensorJob{kind: "disk", target: "31", label: "/"}
	result := resourceSample(client, job)
	if result.in == nil || *result.in != 25 || *result.used != 2048000000000 || *result.capacity != 8192000000000 {
		t.Fatal(result)
	}
	for i, value := range []any{storageType + "2", []byte("/srv"), 0, 0, 2000000001} {
		before := client.packet.Variables[i].Value
		client.packet.Variables[i].Value = value
		if result = resourceSample(client, job); result.in != nil || result.problem == "" {
			t.Fatal(i, result)
		}
		client.packet.Variables[i].Value = before
	}
	client.packet.Variables[0].Value = storageType + "2"
	job.kind = "ram"
	if result = resourceSample(client, job); result.in == nil || *result.in != 25 {
		t.Fatal(result)
	}
}

func TestRAMFallback(t *testing.T) {
	client := resourceAgent(
		snmp.SnmpPDU{Name: memTotal, Type: snmp.Integer, Value: 1024},
		snmp.SnmpPDU{Name: memFree, Type: snmp.Integer, Value: 256},
	)
	choices, err := resourceChoices(client, "ram")
	if err != nil || len(choices) != 1 || choices[0].Target != "ucd" || choices[0].Capacity != 1048576 {
		t.Fatal(choices, err)
	}
	result := resourceSample(client, sensorJob{kind: "ram", target: choices[0].Target})
	if result.in == nil || *result.in != 75 || *result.used != 786432 {
		t.Fatal(result)
	}
}

func TestSystemAndAgentUptime(t *testing.T) {
	client := resourceAgent(
		snmp.SnmpPDU{Name: hostUptime, Type: snmp.TimeTicks, Value: uint32(12050)},
		snmp.SnmpPDU{Name: uptime, Type: snmp.TimeTicks, Value: uint32(200)},
	)
	for _, target := range []string{hostUptime, uptime} {
		choices, err := resourceChoices(client, "uptime")
		if err != nil || len(choices) != 1 || choices[0].Target != target {
			t.Fatal(choices, err)
		}
		result := resourceSample(client, sensorJob{kind: "uptime", target: target})
		if result.in == nil || *result.in != float64(client.packet.Variables[0].Value.(uint32))/100 {
			t.Fatal(result)
		}
		client.packet.Variables = client.packet.Variables[1:]
	}
	if _, err := resourceChoices(client, "uptime"); err == nil {
		t.Fatal("Fehlende Betriebszeit akzeptiert")
	}
}
