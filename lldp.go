package main

import (
	"context"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	snmp "github.com/gosnmp/gosnmp"
)

const lldpRoot = "1.0.8802.1.1.2."
const lldpLocal = lldpRoot + "1.3."
const lldpRemote = lldpRoot + "1.4.1.1."
const lldpManagement = lldpRoot + "1.4.2.1.3"

type lldpIdentity struct {
	Name    string `json:"name"`
	Chassis string `json:"chassis"`
}

type lldpNeighbor struct {
	lldpIdentity
	Local     string   `json:"local"`
	Remote    string   `json:"remote"`
	Addresses []string `json:"addresses"`
}

type lldpReport struct {
	lldpIdentity
	Neighbors []lldpNeighbor `json:"neighbors"`
}

func lldpText(p snmp.SnmpPDU) string {
	raw, ok := p.Value.([]byte)
	if len(raw) > 255 {
		return ""
	}
	if ok {
		p.Value = []byte(strings.TrimRight(string(raw), "\x00"))
	}
	return strings.ReplaceAll(strings.ReplaceAll(display(p), "\r", " "), "\n", " ")
}

func chassisKey(kind, p snmp.SnmpPDU) string {
	raw, _ := p.Value.([]byte)
	if !numeric(kind) || len(raw) == 0 || len(raw) > 255 {
		return ""
	}
	subtype := number(kind)
	if subtype == 0 || subtype > 7 {
		return ""
	}
	return strconv.FormatUint(subtype, 10) + ":" + hex.EncodeToString(raw)
}

func lldpPort(kind, id, description snmp.SnmpPDU) string {
	if numeric(kind) && number(kind) == 3 {
		if desc := lldpText(description); desc != "" {
			return desc
		}
		if raw, _ := id.Value.([]byte); len(raw) == 6 {
			return net.HardwareAddr(raw).String()
		}
	}
	if name := lldpText(id); name != "" {
		return name
	}
	return lldpText(description)
}

func neighborAddress(parts []uint32) string {
	ipv4 := len(parts) == 6 && parts[0] == 1 && parts[1] == 4
	ipv6 := len(parts) == 18 && parts[0] == 2 && parts[1] == 16
	if !ipv4 && !ipv6 {
		return ""
	}
	raw := make([]byte, len(parts)-2)
	for i, b := range parts[2:] {
		if b > 255 {
			return ""
		}
		raw[i] = byte(b)
	}
	ip, ok := netip.AddrFromSlice(raw)
	if !ok || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return ""
	}
	return ip.Unmap().String()
}

func lldpNeighbors(client agent) (lldpReport, error) {
	report := lldpReport{Neighbors: []lldpNeighbor{}}
	identity, err := readValues(client, []string{lldpLocal + "1.0", lldpLocal + "2.0", lldpLocal + "3.0", mib + "1.5.0"})
	if err != nil {
		return report, errRead
	}
	report.Name = lldpText(identity[lldpLocal+"3.0"])
	if report.Name == "" {
		report.Name = lldpText(identity[mib+"1.5.0"])
	}
	report.Chassis = chassisKey(identity[lldpLocal+"1.0"], identity[lldpLocal+"2.0"])
	data := values{}
	indexes := map[string]string{}
	addresses := map[string][]string{}
	local := lldpLocal + "7.1."
	for _, root := range []string{lldpRemote + "5", lldpRemote + "9", lldpRemote + "7", lldpRemote + "4", lldpRemote + "6", lldpRemote + "8", lldpManagement, local + "3", local + "2", local + "4"} {
		rows, next, err := walkPage(client, root, "", 2049)
		if err != nil {
			return report, err
		}
		if next != "" {
			return report, errors.New("Zu viele LLDP-Einträge. Maximal 2.048 je Spalte.")
		}
		for _, p := range rows {
			suffix := strings.TrimPrefix(p.Name, root+".")
			fields := strings.Split(suffix, ".")
			if root == lldpManagement {
				if len(fields) < 4 {
					continue
				}
				key := strings.Join(fields[:3], ".")
				if addr := neighborAddress(oidParts(p.Name)[len(oidParts(root))+3:]); addr != "" {
					addresses[key] = append(addresses[key], addr)
				}
				continue
			}
			if strings.HasPrefix(root, lldpRemote) {
				if len(fields) != 3 || fields[1] == "0" || fields[2] == "0" {
					continue
				}
				indexes[suffix] = fields[1]
				if len(indexes) > 2048 {
					return report, errors.New("Mehr als 2.048 LLDP-Nachbarn.")
				}
			} else if len(fields) != 1 {
				continue
			}
			data[p.Name] = p
		}
		if root == lldpRemote+"7" && len(indexes) == 0 {
			return report, nil
		}
	}
	keys := make([]string, 0, len(indexes))
	for key := range indexes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		index := indexes[key]
		get := func(col string) snmp.SnmpPDU { return data[lldpRemote+col+"."+key] }
		neighbor := lldpNeighbor{
			Local:  lldpPort(data[local+"2."+index], data[local+"3."+index], data[local+"4."+index]),
			Remote: lldpPort(get("6"), get("7"), get("8")), Addresses: addresses[key],
			lldpIdentity: lldpIdentity{Name: lldpText(get("9")), Chassis: chassisKey(get("4"), get("5"))},
		}
		if neighbor.Local == "" {
			neighbor.Local = "LLDP-Port " + index
		}
		report.Neighbors = append(report.Neighbors, neighbor)
	}
	return report, nil
}

var lldpSlots = make(chan struct{}, 8)

func (s sensorEngine) readNeighbors(w http.ResponseWriter, r *http.Request) {
	select {
	case lldpSlots <- struct{}{}:
		defer func() { <-lldpSlots }()
	default:
		http.Error(w, "Zu viele gleichzeitige LLDP-Abfragen. Bitte später erneut versuchen.", 429)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	client, err := s.client(ctx, id)
	if err != nil {
		http.Error(w, "SNMP-Zugang oder Erreichbarkeit prüfen.", 400)
		return
	}
	defer client.Close()
	report, err := lldpNeighbors(client)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	reply(w, report)
}
