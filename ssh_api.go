package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const sshInventory = `
 'sshPort',coalesce(sc.port,sg.port),'sshGroupPort',sg.port,'sshOwn',sc.device_id IS NOT NULL,
 'sshFingerprint',sh.fingerprint,`
const sshJoins = `
 LEFT JOIN ssh_devices sc ON sc.device_id=d.id
 LEFT JOIN ssh_groups sg ON sg.group_name=d.group_name
 LEFT JOIN ssh_hosts sh ON sh.device_id=d.id AND sh.port=coalesce(sc.port,sg.port)
`

func (s sensorEngine) sshAccess(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ctx, cancel := context.WithTimeout(r.Context(), 11*time.Second)
	defer cancel()
	grouped := strings.HasSuffix(r.URL.Path, "/group-ssh")
	if r.Method == http.MethodDelete {
		err := s.deleteSSH(ctx, id, grouped)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Zugang fehlt oder wird noch von SSH-Sensoren benötigt.", 409)
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	var body struct {
		sshLogin
		Port        uint16
		Fingerprint string
		Inherit     bool
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Port == 0 {
		http.Error(w, "SSH-Port angeben.", 400)
		return
	}
	e := sshEndpoint{login: body.sshLogin, port: body.Port}
	err := s.db.QueryRowContext(ctx, `SELECT d.address,d.group_name,coalesce(h.fingerprint,'') FROM devices d
 LEFT JOIN ssh_hosts h ON h.device_id=d.id AND h.port=$2 WHERE d.id=$1`, id, e.port).Scan(&e.address, &e.group, &e.fingerprint)
	if err != nil {
		fail(w, err)
		return
	}
	if r.Method == http.MethodPost {
		var fingerprint string
		_, err = e.dial(ctx, &fingerprint)
		if fingerprint == "" {
			http.Error(w, errSSHConnect.Error(), 502)
			return
		}
		reply(w, map[string]string{"fingerprint": fingerprint, "previous": e.fingerprint})
		return
	}
	mode := "device"
	if grouped {
		mode = "group"
	} else if strings.HasSuffix(r.URL.Path, "/ssh/host") {
		mode = "host"
		if body.Inherit {
			mode = "inherit"
		}
		e, err = s.sshEndpoint(ctx, id, body.Inherit)
		if err != nil || body.Port != e.port {
			http.Error(w, errSSHAccess.Error(), 409)
			return
		}
	}
	e.fingerprint = body.Fingerprint
	client, err := e.dial(ctx, nil)
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	client.Close()
	if err = s.storeSSH(ctx, id, e, mode); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) linuxMetrics(ctx context.Context, id int64, kind string) ([]linuxMetric, error) {
	if _, ok := linuxCommands[kind]; !ok {
		return nil, errors.New("Unbekannter SSH-Sensor")
	}
	network, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	client, err := s.sshClient(network, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	return linuxQuery(client, kind)
}

func (s sensorEngine) inspectSSH(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	metrics, err := s.linuxMetrics(r.Context(), id, r.URL.Query().Get("kind"))
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	reply(w, metrics)
}
