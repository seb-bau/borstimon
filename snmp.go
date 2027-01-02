package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	snmp "github.com/gosnmp/gosnmp"
)

const (
	mib     = "1.3.6.1.2.1."
	ifTable = mib + "2.2.1."
	ifX     = mib + "31.1.1.1."
	uptime  = mib + "1.3.0"
)

var names = map[string]string{
	mib + "1.1": "sysDescr", mib + "1.2": "sysObjectID", mib + "1.3": "sysUpTime",
	mib + "1.4": "sysContact", mib + "1.5": "sysName", mib + "1.6": "sysLocation",
	mib + "2.1": "ifNumber", ifTable + "1": "ifIndex", ifTable + "2": "ifDescr", ifTable + "3": "ifType",
	ifTable + "4": "ifMtu", ifTable + "5": "ifSpeed", ifTable + "6": "ifPhysAddress", ifTable + "7": "ifAdminStatus",
	ifTable + "8": "ifOperStatus", ifTable + "10": "ifInOctets", ifTable + "13": "ifInDiscards", ifTable + "19": "ifOutDiscards", ifTable + "14": "ifInErrors", ifTable + "16": "ifOutOctets",
	ifTable + "20": "ifOutErrors", ifX + "1": "ifName", ifX + "6": "ifHCInOctets", ifX + "10": "ifHCOutOctets",
	ifX + "15": "ifHighSpeed", ifX + "18": "ifAlias", ifX + "19": "ifCounterDiscontinuityTime",
}

type agent interface {
	Get([]string) (*snmp.SnmpPacket, error)
	GetBulk([]string, uint8, uint32) (*snmp.SnmpPacket, error)
}

func oidParts(oid string) []uint32 {
	parts := strings.Split(oid, ".")
	if len(parts) < 2 || len(parts) > 128 || parts[0] != "1" || (parts[1] != "3" && !strings.HasPrefix(oid, lldpRoot)) {
		return nil
	}
	numbers := make([]uint32, len(parts))
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return nil
		}
		numbers[i] = uint32(n)
	}
	return numbers
}

func present(p snmp.SnmpPDU) bool {
	return p.Value != nil && p.Type != snmp.NoSuchInstance && p.Type != snmp.NoSuchObject && p.Type != snmp.EndOfMibView
}

func numeric(p snmp.SnmpPDU) bool {
	switch p.Type {
	case snmp.Integer, snmp.Counter32, snmp.Counter64, snmp.Gauge32, snmp.TimeTicks, snmp.Uinteger32:
		return present(p)
	}
	return false
}

func display(p snmp.SnmpPDU) string {
	if !present(p) {
		return ""
	}
	if raw, ok := p.Value.([]byte); ok {
		if len(raw) > 1024 {
			raw = raw[:1024]
		}
		if !utf8.Valid(raw) || strings.ContainsAny(string(raw), "\x00\x01\x02\x03") {
			return hex.EncodeToString(raw)
		}
		return strings.TrimSpace(string(raw))
	}
	return fmt.Sprint(p.Value)
}

type values map[string]snmp.SnmpPDU

var errRead = errors.New("SNMP-Abfrage fehlgeschlagen. Adresse, Port, Zugangsdaten und Leserechte prüfen.")

func validResponse(client agent, packet *snmp.SnmpPacket) bool {
	if packet == nil || packet.Error != snmp.NoError || packet.PDUType == snmp.Report {
		return false
	}
	if session, ok := client.(*snmp.GoSNMP); ok && session.Version == snmp.Version3 {
		return packet.Version == snmp.Version3 && packet.PDUType == snmp.GetResponse && packet.MsgFlags&snmp.AuthPriv == session.MsgFlags&snmp.AuthPriv
	}
	return true
}

func readValues(client agent, oids []string) (values, error) {
	result := values{}
	packet, err := client.Get(oids)
	if err != nil || !validResponse(client, packet) {
		return nil, errRead
	}
	for _, p := range packet.Variables {
		if present(p) {
			result[strings.TrimPrefix(p.Name, ".")] = p
		}
	}
	return result, nil
}

func walkPage(client agent, root, cursor string, limit int) ([]snmp.SnmpPDU, string, error) {
	if cursor == "" {
		cursor = root
	}
	last := oidParts(cursor)
	if last == nil || oidParts(root) == nil || (cursor != root && !strings.HasPrefix(cursor, root+".")) {
		return nil, "", errors.New("Ungültige OID")
	}
	rows := []snmp.SnmpPDU{}
	for len(rows) < limit {
		packet, err := client.GetBulk([]string{cursor}, 0, uint32(min(16, limit-len(rows))))
		if err != nil || !validResponse(client, packet) {
			return nil, "", errRead
		}
		if len(packet.Variables) == 0 {
			return rows, "", nil
		}
		for _, p := range packet.Variables {
			p.Name = strings.TrimPrefix(p.Name, ".")
			if !present(p) || !strings.HasPrefix(p.Name, root+".") {
				return rows, "", nil
			}
			parts := oidParts(p.Name)
			if slices.Compare(parts, last) <= 0 {
				return nil, "", errors.New("Gerät liefert keine fortlaufenden OIDs")
			}
			cursor, last = p.Name, parts
			rows = append(rows, p)
			if len(rows) == limit {
				return rows, cursor, nil
			}
		}
	}
	return rows, "", nil
}

type portInfo struct {
	Index, Name, Alias string
	Speed              uint64
	Status             int
}

func number(p snmp.SnmpPDU) uint64 { return snmp.ToBigInt(p.Value).Uint64() }

func portDetails(data values, index string) portInfo {
	name := display(data[ifX+"1."+index])
	if name == "" {
		name = display(data[ifTable+"2."+index])
	}
	speed := number(data[ifX+"15."+index]) * 1000000
	if speed == 0 {
		speed = number(data[ifTable+"5."+index])
	}
	return portInfo{index, name, display(data[ifX+"18."+index]), speed, int(number(data[ifTable+"8."+index]))}
}

func discover(client agent) ([]portInfo, error) {
	ports := []portInfo{}
	data := values{}
	indexes := []string{}
	for _, column := range []string{ifTable + "1", ifTable + "2", ifX + "1", ifX + "18", ifTable + "8", ifTable + "5", ifX + "15"} {
		rows, next, err := walkPage(client, column, "", 2049)
		if err != nil {
			return nil, err
		}
		if next != "" {
			return nil, errors.New("Mehr als 2048 Schnittstellen. Auswahl zu groß.")
		}
		for _, p := range rows {
			data[p.Name] = p
			if column == ifTable+"1" {
				indexes = append(indexes, strings.TrimPrefix(p.Name, column+"."))
			}
		}
	}
	for _, index := range indexes {
		port := portDetails(data, index)
		if port.Name != "" {
			ports = append(ports, port)
		}
	}
	return ports, nil
}

type browserRow struct {
	OID, Name, Type, Value string
	Numeric                bool
}

func browse(client agent, root, cursor string, exact bool) ([]browserRow, string, error) {
	var entries []snmp.SnmpPDU
	var next string
	if exact {
		if oidParts(root) == nil {
			return nil, "", errors.New("Ungültige OID")
		}
		data, err := readValues(client, []string{root})
		if err != nil {
			return nil, "", err
		}
		if p, ok := data[root]; ok {
			p.Name = root
			entries = append(entries, p)
		}
	} else {
		var err error
		entries, next, err = walkPage(client, root, cursor, 64)
		if err != nil {
			return nil, "", err
		}
	}
	rows := []browserRow{}
	for _, p := range entries {
		base := p.Name[:strings.LastIndex(p.Name, ".")]
		rows = append(rows, browserRow{p.Name, names[base], p.Type.String(), display(p), numeric(p)})
	}
	return rows, next, nil
}
