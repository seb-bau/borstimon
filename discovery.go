package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

type candidate struct {
	Address  string `json:"address"`
	MAC      string `json:"mac"`
	Name     string `json:"name"`
	Neighbor bool   `json:"neighbor"`
	Lease    bool   `json:"lease"`
	Conflict bool   `json:"conflict"`
	Known    string `json:"known"`
	ID       int64  `json:"id,omitempty"`
}

type sightings map[netip.Addr]candidate

func (items sightings) observe(address, hardware, name string, lease bool) {
	ip, err := netip.ParseAddr(address)
	mac, macErr := net.ParseMAC(hardware)
	if err != nil || !ip.Is4() || !ip.IsPrivate() || macErr != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
		return
	}
	item, exists := items[ip]
	if !exists {
		item = candidate{Address: ip.String(), Name: ip.String(), MAC: mac.String()}
	}
	if item.MAC != mac.String() {
		item.Conflict = true
	}
	if lease {
		item.Lease = true
		if len(name) <= 64 && validTarget(name) {
			item.Name = name
		}
	} else {
		item.Neighbor = true
	}
	items[ip] = item
}

func (items sightings) neighbors(raw []byte) error {
	var entries []struct {
		Dst, LLAddr string
		State       []string
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	for _, entry := range entries {
		for _, state := range entry.State {
			switch state {
			case "REACHABLE", "STALE", "DELAY", "PROBE", "PERMANENT":
				items.observe(entry.Dst, entry.LLAddr, "", false)
			}
		}
	}
	return nil
}

func (items sightings) leases(file io.Reader, now int64) error {
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		parts := strings.Fields(scanner.Text())
		if len(parts) < 4 {
			continue
		}
		expiry, err := strconv.ParseInt(parts[0], 10, 64)
		if err == nil && (expiry == 0 || expiry > now) {
			items.observe(parts[2], parts[1], parts[3], true)
		}
	}
	return scanner.Err()
}

func localInventory(parent context.Context) (sightings, []string) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	items := sightings{}
	warnings := []string{}
	binary := "/usr/bin/ip"
	if _, err := os.Stat(binary); os.IsNotExist(err) {
		binary = "/usr/sbin/ip"
	}
	data, err := exec.CommandContext(ctx, binary, "-j", "-4", "neigh", "show").Output()
	if err != nil || items.neighbors(data) != nil {
		warnings = append(warnings, "Nachbartabelle nicht verfügbar. Bitte iproute2 und die Dienstrechte prüfen.")
	}
	if path := os.Getenv("BORSTIMON_DHCP_LEASES"); path != "" {
		file, err := os.Open(path)
		if err == nil {
			defer file.Close()
			info, statErr := file.Stat()
			if statErr != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
				warnings = append(warnings, "DHCP-Leases müssen als reguläre Datei bis 8 MiB vorliegen.")
			} else {
				err = items.leases(file, time.Now().Unix())
			}
		}
		if err != nil {
			warnings = append(warnings, "DHCP-Leases nicht lesbar. Bitte Pfad und Dateirechte prüfen.")
		}
	}
	return items, warnings
}

type discoveryService struct {
	db   *sql.DB
	read func(context.Context) (sightings, []string)
}

func (d discoveryService) list(w http.ResponseWriter, r *http.Request) {
	filter := strings.TrimSpace(r.URL.Query().Get("network"))
	var network netip.Prefix
	if filter != "" {
		var err error
		network, err = netip.ParsePrefix(filter)
		if err != nil || !network.Addr().Is4() {
			http.Error(w, "Bitte ein IPv4-Netz in CIDR-Schreibweise angeben, z. B. 192.168.1.0/24.", 400)
			return
		}
	}
	items, warnings := d.read(r.Context())
	known, err := knownAddresses(r.Context(), d.db)
	if err != nil {
		fail(w, err)
		return
	}
	if r.URL.Query().Get("summary") == "1" {
		count := 0
		for ip, item := range items {
			if _, ok := known[ip]; !ok && !item.Conflict && (!network.IsValid() || network.Contains(ip)) {
				count++
			}
		}
		reply(w, map[string]int{"count": count})
		return
	}
	addresses := []netip.Addr{}
	for ip := range items {
		if !network.IsValid() || network.Contains(ip) {
			addresses = append(addresses, ip)
		}
	}
	slices.SortFunc(addresses, netip.Addr.Compare)
	if len(addresses) > 1000 {
		warnings = append(warnings, "Nur die ersten 1.000 Adressen werden angezeigt. Bitte das Netz eingrenzen.")
		addresses = addresses[:1000]
	}
	results := make([]candidate, 0, len(addresses))
	for _, ip := range addresses {
		item := items[ip]
		item.Known = known[ip]
		results = append(results, item)
	}
	reply(w, map[string]any{"items": results, "warnings": warnings})
}

type inventoryReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func knownAddresses(ctx context.Context, db inventoryReader) (map[netip.Addr]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT address,name FROM devices ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[netip.Addr]string{}
	for rows.Next() {
		var address, name string
		if err = rows.Scan(&address, &name); err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(address); err == nil {
			known[ip.Unmap()] = name
		}
	}
	return known, rows.Err()
}

func (d discoveryService) adopt(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Group string
		Items []struct{ Address, Name, MAC string }
	}
	if !decodeLimit(w, r, &body, 512<<10) {
		return
	}
	if len(body.Items) < 1 || len(body.Items) > 1000 {
		http.Error(w, "Bitte 1 bis 1.000 Geräte wählen.", 400)
		return
	}
	ctx := r.Context()
	seen, _ := d.read(ctx)
	selected := make([]candidate, 0, len(body.Items))
	for _, choice := range body.Items {
		input := deviceInput{Name: choice.Name, Group: body.Group, Address: choice.Address}
		if !input.normalize() {
			http.Error(w, "Bitte Namen und Gruppe für alle Geräte prüfen.", 400)
			return
		}
		ip, _ := netip.ParseAddr(input.Address)
		entry, ok := seen[ip]
		if !ok || entry.Conflict || entry.MAC != choice.MAC {
			http.Error(w, "Die Geräteliste hat sich geändert. Bitte neu einlesen und die Auswahl prüfen.", 409)
			return
		}
		entry.Name = input.Name
		selected = append(selected, entry)
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72450311)"); err != nil {
		fail(w, err)
		return
	}
	known, err := knownAddresses(ctx, tx)
	if err != nil {
		fail(w, err)
		return
	}
	created := []candidate{}
	for _, item := range selected {
		ip := netip.MustParseAddr(item.Address)
		if _, ok := known[ip]; ok {
			continue
		}
		err = tx.QueryRowContext(ctx, "INSERT INTO devices(name,address,group_name) VALUES($1,$2,$3) RETURNING id", item.Name, item.Address, strings.TrimSpace(body.Group)).Scan(&item.ID)
		if err != nil {
			fail(w, err)
			return
		}
		known[ip] = item.Name
		created = append(created, item)
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	reply(w, created)
}
