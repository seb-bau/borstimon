package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const mapSchema = `
CREATE TABLE IF NOT EXISTS network_maps(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name varchar(64) NOT NULL,
 revision bigint NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS map_nodes(
 map_id bigint REFERENCES network_maps ON DELETE CASCADE,
 device bigint REFERENCES devices ON DELETE CASCADE,
 x integer NOT NULL, y integer NOT NULL,
 PRIMARY KEY(map_id,device)
);
CREATE TABLE IF NOT EXISTS map_links(
 map_id bigint NOT NULL,
 a bigint NOT NULL, b bigint NOT NULL,
 port_a text NOT NULL, port_b text NOT NULL,
 sensor bigint REFERENCES snmp_sensors ON DELETE SET NULL,
 lldp boolean NOT NULL,
 PRIMARY KEY(map_id,a,b,port_a,port_b),
 FOREIGN KEY(map_id,a) REFERENCES map_nodes ON DELETE CASCADE,
 FOREIGN KEY(map_id,b) REFERENCES map_nodes ON DELETE CASCADE,
 CHECK(a<b)
);
CREATE INDEX IF NOT EXISTS map_membership ON map_nodes(device);
CREATE INDEX IF NOT EXISTS map_traffic ON map_links(sensor);`

type mapNode struct {
	Device int64 `json:"device"`
	X      int   `json:"x"`
	Y      int   `json:"y"`
}

type mapLink struct {
	A      int64  `json:"a"`
	B      int64  `json:"b"`
	PortA  string `json:"port_a"`
	PortB  string `json:"port_b"`
	Sensor int64  `json:"sensor"`
	LLDP   bool   `json:"lldp"`
}

type networkMap struct {
	Name     string    `json:"name"`
	Revision int64     `json:"revision"`
	Nodes    []mapNode `json:"nodes"`
	Links    []mapLink `json:"links"`
}

const readMaps = `SELECT coalesce(json_agg(json_build_object(
 'id',m.id,'name',m.name,'revision',m.revision,
 'nodes',coalesce((SELECT json_agg(json_build_object('device',device,'x',x,'y',y) ORDER BY device) FROM map_nodes WHERE map_id=m.id),'[]'),
 'links',coalesce((SELECT json_agg(json_build_object('a',a,'b',b,'port_a',port_a,'port_b',port_b,'sensor',coalesce(sensor,0),'lldp',lldp)
 ORDER BY a,b,port_a,port_b) FROM map_links WHERE map_id=m.id),'[]')
 ) ORDER BY m.name,m.id),'[]') FROM network_maps m`

func (m *networkMap) validate() error {
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" || utf8.RuneCountInString(m.Name) > 64 || strings.ContainsAny(m.Name, "\x00\r\n") || len(m.Nodes) < 1 || len(m.Nodes) > 1000 || m.Links == nil || len(m.Links) > 4096 {
		return errors.New("Bitte einen Kartennamen, 1 bis 1.000 Geräte und höchstens 4.096 Verbindungen angeben.")
	}
	nodes := map[int64]bool{}
	for _, n := range m.Nodes {
		if n.Device <= 0 || nodes[n.Device] || n.X < -1000000 || n.X > 1000000 || n.Y < -1000000 || n.Y > 1000000 {
			return errors.New("Gerät oder Position ungültig.")
		}
		nodes[n.Device] = true
	}
	seen := map[mapLink]bool{}
	for i, l := range m.Links {
		l.PortA, l.PortB = strings.TrimSpace(l.PortA), strings.TrimSpace(l.PortB)
		if l.A > l.B {
			l.A, l.B = l.B, l.A
			l.PortA, l.PortB = l.PortB, l.PortA
		}
		if !nodes[l.A] || !nodes[l.B] || l.A == l.B || l.Sensor < 0 || utf8.RuneCountInString(l.PortA) > 256 || utf8.RuneCountInString(l.PortB) > 256 || strings.ContainsAny(l.PortA+l.PortB, "\x00\r\n") {
			return errors.New("Anschlüsse oder Geräte der Verbindung ungültig.")
		}
		m.Links[i] = l
		l.Sensor, l.LLDP = 0, false
		if seen[l] {
			return errors.New("Diese Verbindung ist bereits vorhanden.")
		}
		seen[l] = true
	}
	return nil
}

func (s sensorEngine) mapRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/maps", func(w http.ResponseWriter, r *http.Request) { rowJSON(w, s.db.QueryRowContext(r.Context(), readMaps)) })
	mux.HandleFunc("POST /api/maps", s.saveMap)
	mux.HandleFunc("PUT /api/maps/{id}", s.saveMap)
	mux.HandleFunc("DELETE /api/maps/{id}", s.saveMap)
	mux.HandleFunc("POST /api/maps/{id}/dependency", s.mapDependency)
}

func mapConflict(w http.ResponseWriter) {
	http.Error(w, "Karte, Geräte oder Sensoren wurden geändert. Bitte neu laden und erneut prüfen.", 409)
}

func (s sensorEngine) saveMap(w http.ResponseWriter, r *http.Request) {
	var body networkMap
	if !decodeLimit(w, r, &body, 6<<20) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	create := r.Method == http.MethodPost
	if (!create && (err != nil || id < 1 || body.Revision < 1)) || (create && body.Revision != 0) {
		http.Error(w, "Ungültige Kartenversion.", 400)
		return
	}
	if r.Method != http.MethodDelete {
		if err = body.validate(); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	tx := beginBatch(w, r, s.db)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	ctx := r.Context()
	var revision int64
	switch r.Method {
	case http.MethodPost:
		err = tx.QueryRowContext(ctx, "INSERT INTO network_maps(name) VALUES($1) RETURNING id,revision", body.Name).Scan(&id, &revision)
	case http.MethodDelete:
		err = tx.QueryRowContext(ctx, "DELETE FROM network_maps WHERE id=$1 AND revision=$2 RETURNING revision", id, body.Revision).Scan(&revision)
	case http.MethodPut:
		err = tx.QueryRowContext(ctx, "UPDATE network_maps SET name=$3,revision=revision+1 WHERE id=$1 AND revision=$2 RETURNING revision", id, body.Revision, body.Name).Scan(&revision)
		if err == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM map_nodes WHERE map_id=$1", id)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		mapConflict(w)
		return
	}
	if err == nil && r.Method != http.MethodDelete {
		nodes, _ := json.Marshal(body.Nodes)
		links, _ := json.Marshal(body.Links)
		var count int
		err = tx.QueryRowContext(ctx, `WITH saved AS (
   INSERT INTO map_nodes(map_id,device,x,y)
   SELECT $1,n.device,n.x,n.y FROM jsonb_to_recordset($2::jsonb) n(device bigint,x int,y int)
   JOIN devices d ON d.id=n.device RETURNING device)
   SELECT count(*) FROM saved`, id, string(nodes)).Scan(&count)
		if err == nil && count != len(body.Nodes) {
			mapConflict(w)
			return
		}
		if err == nil && len(body.Links) > 0 {
			err = tx.QueryRowContext(ctx, `WITH saved AS (
    INSERT INTO map_links(map_id,a,b,port_a,port_b,sensor,lldp)
    SELECT $1,l.a,l.b,l.port_a,l.port_b,nullif(l.sensor,0),l.lldp
    FROM jsonb_to_recordset($2::jsonb) l(a bigint,b bigint,port_a text,port_b text,sensor bigint,lldp boolean)
    WHERE l.sensor=0 OR EXISTS(SELECT 1 FROM snmp_sensors t WHERE t.id=l.sensor AND t.kind='traffic' AND t.device_id IN(l.a,l.b))
    RETURNING a)
    SELECT count(*) FROM saved`, id, string(links)).Scan(&count)
			if err == nil && count != len(body.Links) {
				mapConflict(w)
				return
			}
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": id, "revision": revision})
}

func (s sensorEngine) mapDependency(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision, Parent, Child, Source, Previous int64
		Confirm                                   bool
	}
	if !decode(w, r, &body) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 || body.Parent < 1 || body.Child < 1 || body.Parent == body.Child || body.Source == 0 || body.Source == -1<<63 || !body.Confirm {
		http.Error(w, "Bitte die Alarmabhängigkeit ausdrücklich bestätigen.", 400)
		return
	}
	tx := beginBatch(w, r, s.db)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	ctx := r.Context()
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM network_maps m JOIN map_links l ON l.map_id=m.id
 LEFT JOIN device_dependencies d ON d.device_id=$4
 WHERE m.id=$1 AND m.revision=$2 AND l.a=least($3::bigint,$4::bigint) AND l.b=greatest($3,$4)
 AND coalesce(d.sensor_id,-d.ping_id,0)=$6
 AND (EXISTS(SELECT 1 FROM ping_sensors WHERE id=-$5::bigint AND device_id=$3)
 OR EXISTS(SELECT 1 FROM snmp_sensors WHERE id=$5 AND device_id=$3)))`, id, body.Revision, body.Parent, body.Child, body.Source, body.Previous).Scan(&valid)
	if err == nil && !valid {
		mapConflict(w)
		return
	}
	if err == nil {
		err = setDependency(ctx, tx, body.Child, body.Source)
	}
	if errors.Is(err, errDependency) {
		http.Error(w, err.Error(), 400)
		return
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
