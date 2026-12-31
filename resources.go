package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	snmp "github.com/gosnmp/gosnmp"
)

const (
	processorLoad = mib + "25.3.3.1.2"
	hostUptime    = mib + "25.1.1.0"
	storageTable  = mib + "25.2.3.1."
	storageType   = mib + "25.2.1."
	cpuIdle       = "1.3.6.1.4.1.2021.11.11.0"
	memTotal      = "1.3.6.1.4.1.2021.4.5.0"
	memFree       = "1.3.6.1.4.1.2021.4.6.0"
)

type resourceChoice struct {
	Target, Name string
	Capacity     float64
}

func nonNegative(p snmp.SnmpPDU) (float64, bool) {
	if !numeric(p) {
		return 0, false
	}
	value, _ := snmp.ToBigInt(p.Value).Float64()
	return value, value >= 0
}

func readCPU(client agent) (float64, int, error) {
	rows, more, err := walkPage(client, processorLoad, "", 4097)
	if err != nil {
		return 0, 0, err
	}
	if more != "" {
		return 0, 0, errors.New("Zu viele Prozessorwerte")
	}
	if len(rows) > 0 {
		total := 0.0
		for _, row := range rows {
			load, ok := nonNegative(row)
			if !ok || load > 100 {
				return 0, 0, errors.New("Ungültige CPU-Auslastung")
			}
			total += load
		}
		return total / float64(len(rows)), len(rows), nil
	}
	data, err := readValues(client, []string{cpuIdle})
	if err != nil {
		return 0, 0, err
	}
	idle, ok := nonNegative(data[cpuIdle])
	if !ok || idle > 100 {
		return 0, 0, errors.New("Keine CPU-Werte. Nach einem SNMP-Neustart etwa eine Minute warten. Andernfalls Zugriff auf hrProcessorLoad oder ssCpuIdle prüfen.")
	}
	return 100 - idle, 0, nil
}

func storageKind(p snmp.SnmpPDU) string {
	switch strings.TrimPrefix(display(p), ".") {
	case storageType + "2":
		return "ram"
	case storageType + "4", storageType + "5", storageType + "10":
		return "disk"
	}
	return ""
}

func storageChoices(client agent, kind string) ([]resourceChoice, error) {
	records := values{}
	var indexes []string
	for _, column := range []string{"2", "3", "4", "5", "6"} {
		oid := storageTable + column
		rows, next, err := walkPage(client, oid, "", 2049)
		if err != nil {
			return nil, err
		}
		if next != "" {
			return nil, errors.New("Mehr als 2048 Speichereinträge")
		}
		for _, row := range rows {
			records[row.Name] = row
			if column == "2" && storageKind(row) == kind {
				indexes = append(indexes, strings.TrimPrefix(row.Name, oid+"."))
			}
		}
	}
	var choices []resourceChoice
	for _, index := range indexes {
		name := display(records[storageTable+"3."+index])
		size, sizeOK := nonNegative(records[storageTable+"5."+index])
		unit, unitOK := nonNegative(records[storageTable+"4."+index])
		used, usedOK := nonNegative(records[storageTable+"6."+index])
		if name != "" && sizeOK && unitOK && usedOK && used <= size && size*unit > 0 {
			choices = append(choices, resourceChoice{index, name, size * unit})
		}
	}
	if len(choices) == 0 && kind == "ram" {
		data, err := readValues(client, []string{memTotal, memFree})
		if err != nil {
			return nil, err
		}
		total, ok := nonNegative(data[memTotal])
		free, readable := nonNegative(data[memFree])
		if ok && readable && total > 0 && free <= total {
			choices = append(choices, resourceChoice{"ucd", "Physischer Speicher", total * 1024})
		}
	}
	if len(choices) == 0 {
		return nil, errors.New("Kein passender Speicher gefunden. SNMP-Freigabe der hrStorageTable prüfen.")
	}
	return choices, nil
}

func resourceChoices(client agent, kind string) ([]resourceChoice, error) {
	switch kind {
	case "cpu":
		_, _, err := readCPU(client)
		if err != nil {
			return nil, err
		}
		return []resourceChoice{{Target: "all", Name: "CPU-Auslastung"}}, nil
	case "uptime":
		data, err := readValues(client, []string{hostUptime, uptime})
		if err != nil {
			return nil, err
		}
		if data[hostUptime].Type == snmp.TimeTicks {
			return []resourceChoice{{Target: hostUptime, Name: "Systemlaufzeit"}}, nil
		}
		if data[uptime].Type == snmp.TimeTicks {
			return []resourceChoice{{Target: uptime, Name: "SNMP-Laufzeit"}}, nil
		}
		return nil, errors.New("Keine Betriebszeit verfügbar")
	case "ram", "disk":
		return storageChoices(client, kind)
	default:
		return nil, errors.New("Unbekannter Sensortyp")
	}
}

func storageReading(client agent, j sensorJob) (float64, float64, error) {
	if j.kind == "ram" && j.target == "ucd" {
		data, err := readValues(client, []string{memTotal, memFree})
		if err != nil {
			return 0, 0, err
		}
		total, ok := nonNegative(data[memTotal])
		free, readable := nonNegative(data[memFree])
		if !ok || !readable || total <= 0 || free > total {
			return 0, 0, errors.New("Ungültige RAM-Werte")
		}
		return total * 1024, (total - free) * 1024, nil
	}
	var oids []string
	for _, column := range []string{"2", "3", "4", "5", "6"} {
		oids = append(oids, storageTable+column+"."+j.target)
	}
	data, err := readValues(client, oids)
	if err != nil {
		return 0, 0, err
	}
	if storageKind(data[oids[0]]) != j.kind || display(data[oids[1]]) != j.label {
		return 0, 0, errors.New("Speicherzuordnung geändert oder nicht lesbar. Auswahl prüfen.")
	}
	unit, unitOK := nonNegative(data[oids[2]])
	size, sizeOK := nonNegative(data[oids[3]])
	used, usedOK := nonNegative(data[oids[4]])
	if !unitOK || !sizeOK || !usedOK || unit <= 0 || size <= 0 || used > size {
		return 0, 0, errors.New("Ungültige oder fehlende Speicherwerte")
	}
	return size * unit, used * unit, nil
}

func resourceSample(client agent, j sensorJob) reading {
	r := reading{}
	var err error
	var value float64
	switch j.kind {
	case "cpu":
		var count int
		value, count, err = readCPU(client)
		if count > 0 {
			r.processors = &count
		}
	case "ram", "disk":
		var capacity, used float64
		capacity, used, err = storageReading(client, j)
		if err == nil {
			value = used / capacity * 100
			r.capacity, r.used = &capacity, &used
		}
	case "uptime":
		var data values
		data, err = readValues(client, []string{j.target})
		if err == nil {
			ticks, ok := nonNegative(data[j.target])
			if !ok || data[j.target].Type != snmp.TimeTicks {
				err = errors.New("Betriebszeit nicht lesbar")
			} else {
				value = ticks / 100
			}
		}
	default:
		err = fmt.Errorf("Unbekannter Sensortyp %q", j.kind)
	}
	if err != nil {
		r.problem = err.Error()
	} else {
		r.in = &value
	}
	r.at = time.Now()
	return r
}
