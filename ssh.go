package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const sshSchema = `
CREATE TABLE IF NOT EXISTS ssh_groups(
 group_name varchar(48) PRIMARY KEY,
 port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 secret bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS ssh_devices(
 device_id bigint PRIMARY KEY REFERENCES devices ON DELETE CASCADE,
 port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 secret bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS ssh_hosts(
 device_id bigint REFERENCES devices ON DELETE CASCADE,
 port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 fingerprint text NOT NULL,
 PRIMARY KEY(device_id,port)
);`

type sshLogin struct {
	User, Password, PrivateKey, Passphrase string
}

type sshEndpoint struct {
	address, group, fingerprint string
	port                        uint16
	login                       sshLogin
}

var (
	errSSHAccess  = errors.New("SSH-Zugang fehlt oder ist nicht lesbar.")
	errSSHHost    = errors.New("SSH-Hostschlüssel fehlt oder hat sich geändert. Fingerabdruck am Gerät prüfen.")
	errSSHConnect = errors.New("SSH-Verbindung fehlgeschlagen. Adresse, Port und Netzwerk prüfen.")
)

func (l sshLogin) method() (ssh.AuthMethod, error) {
	if strings.TrimSpace(l.User) == "" || len(l.User) > 256 || strings.ContainsAny(l.User, "\x00\r\n") ||
		(l.Password == "") == (l.PrivateKey == "") {
		return nil, errors.New("Benutzer und entweder Passwort oder privaten Schlüssel angeben.")
	}
	if l.Password != "" {
		return ssh.Password(l.Password), nil
	}
	var signer ssh.Signer
	var err error
	if l.Passphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(l.PrivateKey), []byte(l.Passphrase))
	} else {
		signer, err = ssh.ParsePrivateKey([]byte(l.PrivateKey))
	}
	if err != nil {
		return nil, errors.New("Privaten Schlüssel und Passphrase prüfen.")
	}
	return ssh.PublicKeys(signer), nil
}

func (e sshEndpoint) dial(ctx context.Context, probe *string) (*ssh.Client, error) {
	config := &ssh.ClientConfig{User: e.login.User}
	if probe == nil {
		if e.fingerprint == "" {
			return nil, errSSHHost
		}
		method, err := e.login.method()
		if err != nil {
			return nil, err
		}
		config.Auth = []ssh.AuthMethod{method}
	}
	config.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
		actual := ssh.FingerprintSHA256(key)
		if probe != nil {
			*probe = actual
			return errSSHHost
		}
		if actual != e.fingerprint {
			return errSSHHost
		}
		return nil
	}
	addr := net.JoinHostPort(e.address, strconv.Itoa(int(e.port)))
	conn, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errSSHConnect
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(12 * time.Second)
	}
	conn.SetDeadline(deadline)
	context.AfterFunc(ctx, func() { conn.Close() })
	c, channels, requests, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		conn.Close()
		if errors.Is(err, errSSHHost) {
			return nil, errSSHHost
		}
		if probe != nil {
			return nil, errSSHConnect
		}
		return nil, errors.New("SSH-Anmeldung fehlgeschlagen. Benutzer, Zugang und SSH-Dienst prüfen.")
	}
	return ssh.NewClient(c, channels, requests), nil
}

func (s sensorEngine) sshEndpoint(ctx context.Context, id int64, groupOnly bool) (sshEndpoint, error) {
	var e sshEndpoint
	var encrypted []byte
	var scope string
	err := s.db.QueryRowContext(ctx, `SELECT d.address,d.group_name,coalesce(c.port,g.port),coalesce(c.secret,g.secret),
 CASE WHEN c.device_id IS NULL THEN 'ssh:group:'||d.group_name ELSE 'ssh:device:'||d.id::text END,
 coalesce(h.fingerprint,'') FROM devices d
 LEFT JOIN ssh_devices c ON c.device_id=d.id AND NOT $2
 LEFT JOIN ssh_groups g USING(group_name)
 LEFT JOIN ssh_hosts h ON h.device_id=d.id AND h.port=coalesce(c.port,g.port)
 WHERE d.id=$1 AND coalesce(c.port,g.port) IS NOT NULL`, id, groupOnly).Scan(&e.address, &e.group, &e.port, &encrypted, &scope, &e.fingerprint)
	if err != nil {
		return e, errSSHAccess
	}
	box, err := s.cipher()
	if err != nil {
		return e, errSSHAccess
	}
	raw, err := box.Open(nil, nil, encrypted, []byte(scope))
	if err != nil || json.Unmarshal(raw, &e.login) != nil {
		return e, errSSHAccess
	}
	return e, nil
}

func (s sensorEngine) sshClient(ctx context.Context, id int64) (*ssh.Client, error) {
	e, err := s.sshEndpoint(ctx, id, false)
	if err != nil {
		return nil, err
	}
	return e.dial(ctx, nil)
}

func (s sensorEngine) storeSSH(ctx context.Context, id int64, e sshEndpoint, mode string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO ssh_hosts(device_id,port,fingerprint) VALUES($1,$2,$3)
 ON CONFLICT(device_id,port) DO UPDATE SET fingerprint=excluded.fingerprint`, id, e.port, e.fingerprint)
	if err != nil {
		return err
	}
	if mode == "group" || mode == "device" {
		box, err := s.cipher()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(e.login)
		if err != nil {
			return err
		}
		if mode == "group" {
			secret := box.Seal(nil, nil, raw, []byte("ssh:group:"+e.group))
			_, err = tx.ExecContext(ctx, `INSERT INTO ssh_groups(group_name,port,secret) VALUES($1,$2,$3)
    ON CONFLICT(group_name) DO UPDATE SET port=excluded.port,secret=excluded.secret`, e.group, e.port, secret)
		} else {
			secret := box.Seal(nil, nil, raw, []byte("ssh:device:"+strconv.FormatInt(id, 10)))
			_, err = tx.ExecContext(ctx, `INSERT INTO ssh_devices(device_id,port,secret) VALUES($1,$2,$3)
    ON CONFLICT(device_id) DO UPDATE SET port=excluded.port,secret=excluded.secret`, id, e.port, secret)
		}
		if err != nil {
			return err
		}
	} else if mode == "inherit" {
		if _, err = tx.ExecContext(ctx, "DELETE FROM ssh_devices WHERE device_id=$1", id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE snmp_sensors s SET generation=generation+1,next_run=now(),busy_until='-infinity'
 FROM devices d LEFT JOIN ssh_devices c ON c.device_id=d.id WHERE s.device_id=d.id AND starts_with(s.kind,'ssh_')
 AND (d.id=$1 OR ($2 AND d.group_name=$3 AND c.device_id IS NULL))`, id, mode == "group", e.group)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s sensorEngine) deleteSSH(ctx context.Context, id int64, group bool) error {
	var result sql.Result
	var err error
	if group {
		result, err = s.db.ExecContext(ctx, `DELETE FROM ssh_groups g
   WHERE group_name=(SELECT group_name FROM devices WHERE id=$1)
   AND NOT EXISTS (SELECT 1 FROM devices d JOIN snmp_sensors s ON s.device_id=d.id
    LEFT JOIN ssh_devices c ON d.id=c.device_id WHERE d.group_name=g.group_name
    AND c.device_id IS NULL AND starts_with(s.kind,'ssh_'))`, id)
	} else {
		result, err = s.db.ExecContext(ctx, `DELETE FROM ssh_devices WHERE device_id=$1
   AND NOT EXISTS (SELECT 1 FROM snmp_sensors WHERE device_id=$1 AND starts_with(kind,'ssh_'))`, id)
	}
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
