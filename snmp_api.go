package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	snmp "github.com/gosnmp/gosnmp"
)

func loadKey(dir string) ([]byte, error) {
	if dir == "" {
		dir = ".borstimon"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "snmp.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		if _, err = f.Write(key); err != nil {
			f.Close()
			return nil, err
		}
		return key, f.Close()
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("ungültiger SNMP-Schlüssel")
	}
	return key, nil
}

func (s sensorEngine) cipher() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s sensorEngine) client(ctx context.Context, id int64) (*snmp.GoSNMP, error) {
	var address, scope string
	var port uint16
	var secret []byte
	err := s.db.QueryRowContext(ctx, `SELECT d.address,coalesce(c.port,g.port),coalesce(c.secret,g.secret),
 CASE WHEN c.device_id IS NULL THEN 'group:'||d.group_name ELSE d.id::text END
 FROM devices d LEFT JOIN snmp_devices c ON c.device_id=d.id
 LEFT JOIN snmp_groups g ON g.group_name=d.group_name
 WHERE d.id=$1 AND (c.port IS NOT NULL OR g.port IS NOT NULL)`, id).Scan(&address, &port, &secret, &scope)
	if err != nil {
		return nil, err
	}
	box, err := s.cipher()
	if err != nil {
		return nil, err
	}
	community, err := box.Open(nil, nil, secret, []byte(scope))
	if err != nil {
		return nil, err
	}
	return connect(ctx, address, port, string(community))
}

func reply(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

func (s sensorEngine) configure(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Community string
		Port      uint16
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Port == 0 || strings.TrimSpace(body.Community) == "" || len(body.Community) > 255 {
		http.Error(w, "Port und Lese-Community angeben (maximal 255 Byte).", 400)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var address, group string
	if err := s.db.QueryRowContext(r.Context(), "SELECT address,group_name FROM devices WHERE id=$1", id).Scan(&address, &group); err != nil {
		fail(w, err)
		return
	}
	client, err := connect(r.Context(), address, body.Port, body.Community)
	if err == nil {
		defer client.Close()
		_, err = readValues(client, []string{uptime})
	}
	if err != nil {
		http.Error(w, errRead.Error(), 502)
		return
	}
	box, err := s.cipher()
	if err != nil {
		http.Error(w, "SNMP-Schlüssel fehlt.", 500)
		return
	}
	scope := strconv.FormatInt(id, 10)
	grouped := strings.HasSuffix(r.URL.Path, "/group-snmp")
	if grouped {
		scope = "group:" + group
	}
	secret := box.Seal(nil, nil, []byte(body.Community), []byte(scope))
	if grouped {
		_, err = s.db.ExecContext(r.Context(), `WITH updated AS (
   INSERT INTO snmp_groups(group_name,port,secret) VALUES($1,$2,$3)
   ON CONFLICT(group_name) DO UPDATE SET port=excluded.port,secret=excluded.secret RETURNING group_name)
   UPDATE snmp_sensors s SET baseline=NULL,generation=generation+1,next_run=now(),busy_until='-infinity'
   FROM devices d JOIN updated u USING(group_name) LEFT JOIN snmp_devices c ON c.device_id=d.id
   WHERE s.device_id=d.id AND c.device_id IS NULL AND s.kind IN ('traffic','oid','cpu','ram','disk','uptime')`, group, body.Port, secret)
	} else {
		_, err = s.db.ExecContext(r.Context(), `WITH updated AS (
 INSERT INTO snmp_devices(device_id,port,secret) VALUES($1,$2,$3)
 ON CONFLICT(device_id) DO UPDATE SET port=excluded.port,secret=excluded.secret RETURNING device_id)
 UPDATE snmp_sensors SET baseline=NULL,generation=generation+1,next_run=now(),busy_until='-infinity'
 WHERE kind IN ('traffic','oid','cpu','ram','disk','uptime') AND device_id IN (SELECT device_id FROM updated)`, id, body.Port, secret)
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) removeAccess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()
	var err error
	if strings.HasSuffix(r.URL.Path, "/group-snmp") {
		var name string
		err = s.db.QueryRowContext(ctx, `DELETE FROM snmp_groups g
   WHERE g.group_name=(SELECT group_name FROM devices WHERE id=$1)
   AND NOT EXISTS (SELECT 1 FROM devices d JOIN snmp_sensors s ON s.device_id=d.id
    LEFT JOIN snmp_devices c ON d.id=c.device_id WHERE d.group_name=g.group_name AND c.device_id IS NULL AND s.kind IN ('traffic','oid','cpu','ram','disk','uptime'))
   RETURNING group_name`, id).Scan(&name)
	} else {
		var removed int64
		err = s.db.QueryRowContext(ctx, `WITH removed AS (
   DELETE FROM snmp_devices c WHERE c.device_id=$1 AND
   (EXISTS (SELECT 1 FROM devices d JOIN snmp_groups g USING(group_name) WHERE d.id=$1)
   OR NOT EXISTS (SELECT 1 FROM snmp_sensors WHERE device_id=$1 AND kind IN ('traffic','oid','cpu','ram','disk','uptime'))) RETURNING device_id
  ), reset AS (UPDATE snmp_sensors SET baseline=NULL,generation=generation+1,next_run=now(),busy_until='-infinity'
   WHERE kind IN ('traffic','oid','cpu','ram','disk','uptime') AND device_id IN (SELECT device_id FROM removed)) SELECT device_id FROM removed`, id).Scan(&removed)
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Zugang fehlt oder wird noch von Sensoren benötigt.", 409)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) inspect(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	client, err := s.client(r.Context(), id)
	if err != nil {
		http.Error(w, "SNMP-Zugang prüfen und erneut speichern.", 400)
		return
	}
	defer client.Close()
	if strings.HasSuffix(r.URL.Path, "/resources") {
		choices, err := resourceChoices(client, r.URL.Query().Get("kind"))
		if err != nil {
			http.Error(w, err.Error(), 422)
			return
		}
		reply(w, choices)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/ports") {
		ports, err := discover(client)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		reply(w, ports)
		return
	}
	query := r.URL.Query()
	root := strings.TrimPrefix(query.Get("root"), ".")
	rows, next, err := browse(client, root, query.Get("cursor"), query.Get("exact") == "1")
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	reply(w, map[string]any{"rows": rows, "next": next})
}

type selection struct {
	Kind     string
	Targets  []string
	Label    string
	Interval int
}

func validInterval(value int) bool { return value == 30 || value == 60 || value == 300 }

func (s sensorEngine) add(w http.ResponseWriter, r *http.Request) {
	var body selection
	if !decode(w, r, &body) {
		return
	}
	if !validInterval(body.Interval) || len(body.Targets) == 0 || len(body.Targets) > 256 {
		http.Error(w, "Bitte ein Intervall und 1 bis 256 Messziele wählen.", 400)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ctx := r.Context()
	available := map[string]portInfo{}
	if strings.HasPrefix(body.Kind, "ssh_") {
		metrics, err := s.linuxMetrics(ctx, id, body.Kind)
		if err != nil {
			http.Error(w, err.Error(), 422)
			return
		}
		for _, metric := range metrics {
			available[metric.Target] = portInfo{Name: metric.Name}
		}
	} else {
		client, err := s.client(ctx, id)
		if err != nil {
			http.Error(w, "SNMP-Zugang prüfen.", 400)
			return
		}
		defer client.Close()
		switch body.Kind {
		case "cpu", "ram", "disk", "uptime":
			choices, err := resourceChoices(client, body.Kind)
			if err != nil {
				http.Error(w, err.Error(), 422)
				return
			}
			for _, choice := range choices {
				available[choice.Target] = portInfo{Name: choice.Name}
			}
		case "traffic":
			ports, err := discover(client)
			if err != nil {
				http.Error(w, err.Error(), 502)
				return
			}
			for _, port := range ports {
				available[port.Index] = port
			}
		case "oid":
			if len(body.Targets) != 1 || oidParts(body.Targets[0]) == nil {
				http.Error(w, "Ungültige OID.", 400)
				return
			}
			target := body.Targets[0]
			data, err := readValues(client, body.Targets)
			if err != nil || !numeric(data[target]) {
				http.Error(w, "Die OID liefert keinen Zahlenwert.", 400)
				return
			}
			label := strings.TrimSpace(body.Label)
			if label == "" {
				label = target
			}
			available[target] = portInfo{Name: label}
		default:
			http.Error(w, "Unbekannter Sensortyp.", 400)
			return
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	var ids []int64
	for _, target := range body.Targets {
		port, ok := available[target]
		if !ok || utf8.RuneCountInString(port.Name) > 256 || strings.ContainsRune(port.Name, 0) {
			http.Error(w, "Ungültiger Sensor oder Port.", 400)
			return
		}
		var sensorID int64
		err = tx.QueryRowContext(ctx, `INSERT INTO snmp_sensors(device_id,kind,target,label,speed,interval_s)
  VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`, id, body.Kind, target, port.Name, port.Speed, body.Interval).Scan(&sensorID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			fail(w, err)
			return
		}
		ids = append(ids, sensorID)
	}
	if len(ids) == 0 {
		http.Error(w, "Die Auswahl wird bereits überwacht.", 409)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	reply(w, ids)
}

const snmpInventory = `
 'port',COALESCE(c.port,g.port),'groupPort',g.port,'ownAccess',c.device_id IS NOT NULL,'sensors',COALESCE((
 SELECT json_agg(json_build_object(
 'alarm',(SELECT max(level) FROM alert_states WHERE source=t.id),
 'webConfig',t.web_config,'webResult',t.web_result,
 'id',t.id,'kind',t.kind,'label',t.label,'target',t.target,'speed',t.speed,
 'interval',t.interval_s,'paused',t.paused,'busy',t.busy_until>now(),
 'capacity',m.capacity_bytes,'used',m.used_bytes,'processors',m.processors,
 'at',m.measured_at,'incoming',m.incoming,'outgoing',m.outgoing,'problem',m.problem,'status',m.status,
 'inErrors',m.in_errors,'outErrors',m.out_errors,'inDiscards',m.in_discards,'outDiscards',m.out_discards,
 'stale',m.measured_at<now()-(t.interval_s*2+10)*interval '1 second'
 ) ORDER BY t.id)
 FROM snmp_sensors t LEFT JOIN LATERAL (
 SELECT * FROM snmp_samples WHERE sensor_id=t.id ORDER BY measured_at DESC LIMIT 1
 ) m ON t.web_config IS NULL OR t.web_result IS NOT NULL WHERE t.device_id=d.id),'[]'::json),`

const snmpHistory = `
 SELECT json_build_object('now',now(),'points',COALESCE(json_agg(data ORDER BY bucket),'[]'::json)) FROM (
 SELECT date_bin($3::integer*interval '1 second',measured_at,'2000-01-01'::timestamptz) AS bucket,
 json_build_object('at',max(measured_at),'incoming',avg(incoming),'outgoing',avg(outgoing),
 'inErrors',avg(in_errors),'outErrors',avg(out_errors),'inDiscards',avg(in_discards),'outDiscards',avg(out_discards)) AS data
 FROM snmp_samples WHERE sensor_id=$4 AND sensor_id IN (SELECT id FROM snmp_sensors WHERE device_id=$1)
 AND measured_at>=now()-$2::integer*interval '1 hour' GROUP BY bucket) buckets`

func (s sensorEngine) update(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Interval int
		Paused   bool
		Now      bool
	}
	if !decode(w, r, &body) {
		return
	}
	if !body.Now && !validInterval(body.Interval) {
		http.Error(w, "Ungültiges Intervall.", 400)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("sensor"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "Ungültiger Sensor.", 400)
		return
	}
	var res sql.Result
	if body.Now {
		res, err = s.db.ExecContext(r.Context(), `UPDATE snmp_sensors SET next_run=now()
    WHERE device_id=$1 AND id=$2 AND NOT paused AND busy_until<=now()`, r.PathValue("id"), id)
	} else {
		res, err = s.db.ExecContext(r.Context(), `UPDATE snmp_sensors SET interval_s=$3,paused=$4,
  baseline=NULL,generation=generation+1,next_run=now(),busy_until='-infinity'
  WHERE device_id=$1 AND id=$2`, r.PathValue("id"), id, body.Interval, body.Paused)
	}
	if err != nil {
		fail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		http.Error(w, "Sensor fehlt, ist aktiv oder pausiert.", 409)
		return
	}
	w.WriteHeader(204)
}
