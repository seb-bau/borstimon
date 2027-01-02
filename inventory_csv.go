package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
)

type importRow struct {
	Line     int    `json:"line"`
	ID       int64  `json:"id,omitempty"`
	Name     string `json:"name"`
	Address  string `json:"address"`
	Group    string `json:"group"`
	Problem  string `json:"problem,omitempty"`
	Existing bool   `json:"existing,omitempty"`
}

func addressKey(address string) string {
	if ip, err := netip.ParseAddr(address); err == nil {
		return ip.Unmap().String()
	}
	return strings.ToLower(strings.TrimSuffix(address, "."))
}

func parseInventory(data, group string) ([]importRow, error) {
	if len(data) > 1<<20 || strings.ContainsRune(data, 0) {
		return nil, errors.New("Bitte eine UTF-8-Datei mit maximal 1 MiB auswählen.")
	}
	data = strings.TrimSpace(strings.TrimPrefix(data, "\ufeff"))
	first, _, _ := strings.Cut(data, "\n")
	reader := csv.NewReader(strings.NewReader(data))
	if strings.Contains(first, ";") {
		reader.Comma = ';'
	}
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	invalid := errors.New("Erste Zeile mit Name und Adresse sowie optional Gruppe angeben. Komma oder Semikolon als Trennzeichen verwenden.")
	if err != nil || len(header) < 2 || len(header) > 3 {
		return nil, invalid
	}
	columns := map[string]int{}
	for i, title := range header {
		var key string
		switch strings.ToLower(strings.TrimSpace(title)) {
		case "name", "gerätename":
			key = "name"
		case "address", "adresse", "ip", "ip-adresse":
			key = "address"
		case "group", "gruppe":
			key = "group"
		default:
			return nil, invalid
		}
		if _, ok := columns[key]; ok {
			return nil, invalid
		}
		columns[key] = i
	}
	if _, ok := columns["name"]; !ok {
		return nil, invalid
	}
	if _, ok := columns["address"]; !ok {
		return nil, invalid
	}
	var items []importRow
	seen := map[string]int{}
	for {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var failure *csv.ParseError
			if errors.As(err, &failure) {
				return nil, fmt.Errorf("CSV-Format in Zeile %d prüfen.", failure.Line)
			}
			return nil, invalid
		}
		if len(items) >= 1000 {
			return nil, errors.New("Pro Import sind höchstens 1.000 Geräte möglich.")
		}
		line, _ := reader.FieldPos(0)
		row := importRow{Line: line}
		if len(fields) != len(header) {
			row.Problem = "Spaltenzahl stimmt nicht mit der Kopfzeile überein."
		} else {
			input := deviceInput{Name: fields[columns["name"]], Address: fields[columns["address"]], Group: group}
			if index, ok := columns["group"]; ok && strings.TrimSpace(fields[index]) != "" {
				input.Group = fields[index]
			}
			if !input.normalize() || strings.ContainsAny(input.Name+input.Group, "\r\n") {
				row.Problem = "Name, Adresse oder Gruppe ungültig."
			} else if key := addressKey(input.Address); seen[key] != 0 {
				row.Problem = fmt.Sprintf("Doppelte Adresse aus Zeile %d.", seen[key])
			} else {
				seen[key] = line
			}
			row.Name, row.Address, row.Group = input.Name, input.Address, input.Group
		}
		items = append(items, row)
	}
	if len(items) == 0 {
		return nil, errors.New("Die CSV-Datei enthält keine Geräte.")
	}
	return items, nil
}

func markExisting(ctx context.Context, db inventoryReader, items []importRow) error {
	rows, err := db.QueryContext(ctx, "SELECT address FROM devices")
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return err
		}
		known[addressKey(address)] = true
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i, item := range items {
		items[i].Existing = known[addressKey(item.Address)]
	}
	return nil
}

func (s sensorEngine) importCSV(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CSV, Group string
		Lines      []int
	}
	if !decodeLimit(w, r, &body, 3<<20) {
		return
	}
	items, err := parseInventory(body.CSV, body.Group)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	ctx := r.Context()
	if body.Lines == nil {
		if err = markExisting(ctx, s.db, items); err != nil {
			fail(w, err)
			return
		}
		reply(w, items)
		return
	}
	selected := map[int]bool{}
	for _, line := range body.Lines {
		selected[line] = true
	}
	var targets []importRow
	for _, item := range items {
		if selected[item.Line] && item.Problem == "" {
			targets = append(targets, item)
		}
	}
	if len(targets) == 0 || len(body.Lines) != len(targets) {
		http.Error(w, "Bitte nur gültige Zeilen aus der Vorschau auswählen.", 400)
		return
	}
	tx := beginBatch(w, r, s.db)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	if err = markExisting(ctx, tx, targets); err != nil {
		fail(w, err)
		return
	}
	created := []importRow{}
	for _, item := range targets {
		if item.Existing {
			continue
		}
		err = tx.QueryRowContext(ctx, "INSERT INTO devices(name,address,group_name) VALUES($1,$2,$3) RETURNING id", item.Name, item.Address, item.Group).Scan(&item.ID)
		if err != nil {
			fail(w, err)
			return
		}
		created = append(created, item)
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	reply(w, created)
}
