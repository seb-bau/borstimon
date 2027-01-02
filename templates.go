package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
)

const templateSchema = `
CREATE TABLE IF NOT EXISTS device_templates (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name varchar(64) NOT NULL UNIQUE,
 revision integer NOT NULL DEFAULT 1,
 sensors jsonb NOT NULL
);
INSERT INTO device_templates(id,name,sensors) OVERRIDING SYSTEM VALUE VALUES
 (-1,'Erreichbarkeit','[{"kind":"ping","interval":60}]'),
 (-2,'Netzwerkgerät · SNMP','[{"kind":"ping","interval":60},{"kind":"uptime","interval":300}]'),
 (-3,'Server · SNMP','[{"kind":"ping","interval":60},{"kind":"uptime","interval":300},{"kind":"cpu","interval":60},{"kind":"ram","interval":60}]'),
 (-4,'Linux · SSH','[{"kind":"ping","interval":60},{"kind":"ssh_cpu","interval":60},{"kind":"ssh_ram","interval":60},{"kind":"ssh_disk","target":"/","interval":300}]'),
 (-5,'Webserver · HTTPS','[{"kind":"ping","interval":60},{"kind":"certificate","interval":300,"config":{"port":443,"warning":30,"critical":7}}]')
 ON CONFLICT(id) DO NOTHING;`

type sensorSpec struct {
	Kind     string         `json:"kind"`
	Target   string         `json:"target,omitempty"`
	Label    string         `json:"label,omitempty"`
	Interval int            `json:"interval"`
	Network  *networkConfig `json:"network,omitempty"`
	Config   *webConfig     `json:"config,omitempty"`
}

func (spec sensorSpec) valid() bool {
	if !validInterval(spec.Interval) || strings.ContainsRune(spec.Target+spec.Label, 0) || utf8.RuneCountInString(spec.Target) > 256 || utf8.RuneCountInString(spec.Label) > 256 {
		return false
	}
	if spec.Kind != "oid" && spec.Label != "" {
		return false
	}
	if spec.Network != nil {
		if spec.Target != "" || spec.Config != nil {
			return false
		}
		return spec.Network.validate(spec.Kind) == nil
	}
	if spec.Config != nil {
		if spec.Target != "" {
			return false
		}
		config := *spec.Config
		return config.validate(spec.Kind, "device.local") == nil
	}
	switch spec.Kind {
	case "ping", "cpu", "uptime", "ssh_cpu", "ssh_ram":
		return spec.Target == ""
	case "ram":
		return true
	case "disk", "traffic":
		return strings.TrimSpace(spec.Target) != ""
	case "oid":
		return oidParts(spec.Target) != nil
	case "ssh_disk":
		return strings.HasPrefix(spec.Target, "/")
	case "ssh_service":
		return strings.HasSuffix(spec.Target, ".service") && !strings.ContainsAny(spec.Target, " \r\n\t/")
	}
	return false
}

func validateSpecs(specs []sensorSpec) error {
	if len(specs) < 1 || len(specs) > 256 {
		return errors.New("Bitte 1 bis 256 Sensoren wählen.")
	}
	seen := map[[2]string]bool{}
	for _, spec := range specs {
		if !spec.valid() {
			return errors.New("Sensortyp, Messziel oder Intervall ist ungültig.")
		}
		key := [2]string{spec.Kind, spec.Target}
		if spec.Config != nil {
			config := *spec.Config
			config.validate(spec.Kind, "device.local")
			key[1] = config.target()
		}
		if spec.Network != nil {
			key[1] = spec.Network.target()
		}
		if seen[key] {
			return errors.New("Dieses Messziel ist doppelt enthalten.")
		}
		seen[key] = true
	}
	return nil
}

func (s sensorEngine) templateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/templates", func(w http.ResponseWriter, r *http.Request) {
		rowJSON(w, s.db.QueryRowContext(r.Context(), `SELECT COALESCE(json_agg(t ORDER BY id>0,name),'[]') FROM device_templates t`))
	})
	mux.HandleFunc("POST /api/templates", s.saveTemplate)
	mux.HandleFunc("PUT /api/templates/{id}", s.saveTemplate)
	mux.HandleFunc("DELETE /api/templates/{id}", s.saveTemplate)
}

func (s sensorEngine) saveTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision int
		Name     string
		Sensors  []sensorSpec
	}
	if !decodeLimit(w, r, &body, 256<<10) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if r.Method != "POST" && (err != nil || id < 1 || body.Revision < 1) {
		http.Error(w, "Nur eigene Vorlagen können geändert werden.", 400)
		return
	}
	ctx := r.Context()
	var row *sql.Row
	if r.Method == "DELETE" {
		row = s.db.QueryRowContext(ctx, "DELETE FROM device_templates WHERE id=$1 AND revision=$2 RETURNING id", id, body.Revision)
	} else {
		body.Name = strings.TrimSpace(body.Name)
		if body.Name == "" || utf8.RuneCountInString(body.Name) > 64 || strings.ContainsRune(body.Name, 0) {
			http.Error(w, "Bitte einen Namen und 1 bis 256 Sensoren angeben.", 400)
			return
		}
		if err := validateSpecs(body.Sensors); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		raw, err := json.Marshal(body.Sensors)
		if err != nil {
			fail(w, err)
			return
		}
		if r.Method == "POST" {
			row = s.db.QueryRowContext(ctx, "INSERT INTO device_templates(name,sensors) VALUES($1,$2) RETURNING id", body.Name, string(raw))
		} else {
			row = s.db.QueryRowContext(ctx, "UPDATE device_templates SET name=$1,sensors=$2,revision=revision+1 WHERE id=$3 AND revision=$4 RETURNING id", body.Name, string(raw), id, body.Revision)
		}
	}
	err = row.Scan(&id)
	var duplicate *pq.Error
	if errors.As(err, &duplicate) && duplicate.Code == "23505" {
		http.Error(w, "Dieser Vorlagenname ist bereits vergeben.", 409)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Vorlage wurde geändert oder gelöscht. Bitte neu öffnen.", 409)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": id})
}

type preparedSensor struct {
	sensorSpec
	speed   uint64
	paused  bool
	web     any
	network any
}

func matchResource(spec sensorSpec, options []portInfo) (portInfo, bool) {
	var found portInfo
	matches := 0
	for _, option := range options {
		if spec.Target == "" || option.Name == spec.Target {
			found = option
			matches++
		}
	}
	return found, matches == 1 && utf8.RuneCountInString(found.Name) <= 256 && !strings.ContainsRune(found.Name, 0)
}

func templateOptions(client agent, spec sensorSpec) ([]portInfo, error) {
	switch spec.Kind {
	case "traffic":
		return discover(client)
	case "oid":
		data, err := readValues(client, []string{spec.Target})
		if err != nil || !numeric(data[spec.Target]) {
			return nil, errors.New("OID liefert keinen Zahlenwert")
		}
		return []portInfo{{Index: spec.Target, Name: spec.Target}}, nil
	}
	choices, err := resourceChoices(client, spec.Kind)
	if err != nil {
		return nil, err
	}
	var options []portInfo
	for _, choice := range choices {
		options = append(options, portInfo{Index: choice.Target, Name: choice.Name})
	}
	return options, nil
}

func (s sensorEngine) prepareSensors(ctx context.Context, id int64, address string, specs []sensorSpec) ([]preparedSensor, []string) {
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	var client agent
	attempted := false
	cache := map[string][]portInfo{}
	var prepared []preparedSensor
	issues := []string{}
	for _, spec := range specs {
		sensor := preparedSensor{sensorSpec: spec}
		switch spec.Kind {
		case "ping":
		case "tcp", "dns":
			if spec.Network == nil || spec.Network.validate(spec.Kind) != nil {
				issues = append(issues, "Netzwerkeinstellungen ungültig.")
				continue
			}
			raw, err := json.Marshal(spec.Network)
			if err != nil {
				issues = append(issues, "Netzwerkeinstellungen ungültig.")
				continue
			}
			sensor.network = string(raw)
			sensor.Target = spec.Network.target()
			sensor.Label = spec.Network.label()
		case "certificate", "content":
			config := *spec.Config
			if err := config.validate(spec.Kind, address); err != nil {
				issues = append(issues, err.Error())
				continue
			}
			raw, err := json.Marshal(config)
			if err != nil {
				issues = append(issues, "HTTPS-Einstellungen ungültig.")
				continue
			}
			sensor.web = string(raw)
			sensor.Target = config.target()
			sensor.Label = sensor.Target
		case "ssh_cpu", "ssh_ram", "ssh_disk", "ssh_service":
			sensor.Label = spec.Target
			if spec.Kind == "ssh_cpu" {
				sensor.Target = "all"
				sensor.Label = "CPU-Auslastung"
			}
			if spec.Kind == "ssh_ram" {
				sensor.Target = "ram"
				sensor.Label = "Arbeitsspeicher"
			}
		default:
			if !attempted {
				attempted = true
				conn, err := s.client(ctx, id)
				if err == nil {
					client = conn
					defer conn.Close()
				} else {
					issues = append(issues, "SNMP-Zugang prüfen und Vorlage erneut anwenden.")
				}
			}
			if client == nil {
				continue
			}
			key := spec.Kind
			if spec.Kind == "oid" {
				key += spec.Target
			}
			options, ok := cache[key]
			if !ok {
				var err error
				options, err = templateOptions(client, spec)
				if err != nil {
					options = nil
				}
				cache[key] = options
			}
			match, ok := matchResource(spec, options)
			if !ok {
				name := map[string]string{"uptime": "Betriebszeit", "cpu": "CPU", "ram": "RAM", "disk": "Festplatte", "traffic": "Schnittstelle", "oid": "OID"}[spec.Kind]
				issues = append(issues, "SNMP · "+strings.TrimSpace(name+" "+spec.Target)+" nicht verfügbar oder mehrdeutig.")
				continue
			}
			sensor.Target = match.Index
			sensor.Label = match.Name
			if spec.Label != "" {
				sensor.Label = spec.Label
			}
			sensor.speed = match.Speed
		}
		prepared = append(prepared, sensor)
	}
	return prepared, issues
}

func (s sensorEngine) applyTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Template       int64
		Revision       int
		Address, Group string
		Sensors        []sensorSpec
	}
	if !decodeLimit(w, r, &body, 1<<20) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ctx := r.Context()
	var raw []byte
	var sshReady bool
	lookup := `SELECT t.sensors,sh.fingerprint IS NOT NULL FROM device_templates t CROSS JOIN devices d` + sshJoins + `
 WHERE t.id=$1 AND t.revision=$2 AND d.id=$3 AND d.address=$4 AND d.group_name=$5`
	args := []any{body.Template, body.Revision, id, body.Address, body.Group}
	lock := " FOR SHARE OF d,t"
	copying := body.Sensors != nil
	if copying {
		if body.Template != 0 || body.Revision != 0 {
			http.Error(w, "Vorlage und direkte Kopie nicht kombinieren.", 400)
			return
		}
		if err := validateSpecs(body.Sensors); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		lookup = `SELECT '[]'::jsonb,false FROM devices d WHERE d.id=$1 AND d.address=$2 AND d.group_name=$3`
		args = []any{id, body.Address, body.Group}
		lock = " FOR SHARE OF d"
	}
	changed := func(err error) bool {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Gerät oder Vorlage wurde geändert. Bitte neu öffnen.", 409)
			return true
		}
		if err != nil {
			fail(w, err)
			return true
		}
		return false
	}
	if changed(s.db.QueryRowContext(ctx, lookup, args...).Scan(&raw, &sshReady)) {
		return
	}
	specs := body.Sensors
	if !copying {
		if err := json.Unmarshal(raw, &specs); err != nil {
			fail(w, err)
			return
		}
	}
	prepared, issues := s.prepareSensors(ctx, id, body.Address, specs)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	if changed(tx.QueryRowContext(ctx, lookup+lock, args...).Scan(&raw, &sshReady)) {
		return
	}
	added, paused := 0, 0
	for _, sensor := range prepared {
		var result sql.Result
		sensor.paused = copying
		if sensor.Kind == "ping" {
			result, err = tx.ExecContext(ctx, "INSERT INTO ping_sensors(device_id,interval_s,paused) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", id, sensor.Interval, sensor.paused)
		} else {
			if strings.HasPrefix(sensor.Kind, "ssh_") {
				sensor.paused = copying || !sshReady
			}
			result, err = tx.ExecContext(ctx, `INSERT INTO snmp_sensors(device_id,kind,target,label,speed,interval_s,paused,web_config,network_config)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, id, sensor.Kind, sensor.Target, sensor.Label, sensor.speed, sensor.Interval, sensor.paused, sensor.web, sensor.network)
		}
		if err != nil {
			fail(w, err)
			return
		}
		if n, _ := result.RowsAffected(); n == 1 {
			added++
			if sensor.paused {
				paused++
			}
		}
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	if paused > 0 && !copying {
		issues = append(issues, "SSH pausiert. Zugang und Hostschlüssel am Gerät prüfen, dann Sensoren fortsetzen.")
	}
	reply(w, map[string]any{"added": added, "existing": len(prepared) - added, "paused": paused, "issues": issues})
}
