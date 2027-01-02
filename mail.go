package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type mailSettings struct {
	Enabled                            bool
	Host, Mode, User, From, Recipients string
	Port                               uint16
	HasPassword                        bool
	secret                             []byte
}

type mailReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readMail(ctx context.Context, db mailReader) (mailSettings, error) {
	var cfg mailSettings
	var raw []byte
	if err := db.QueryRowContext(ctx, "SELECT config,secret FROM alert_mail WHERE singleton").Scan(&raw, &cfg.secret); err != nil {
		return cfg, err
	}
	err := json.Unmarshal(raw, &cfg)
	cfg.HasPassword = len(cfg.secret) > 0
	return cfg, err
}

func mailAddresses(raw string) ([]string, error) {
	var values []string
	for _, part := range strings.Split(raw, ",") {
		address := strings.TrimSpace(part)
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address || strings.ContainsAny(part, "\r\n\x00") || len(address) > 254 || len(values) >= 20 {
			return nil, errors.New("Bitte gültige E-Mail-Adressen angeben (maximal 20, durch Kommas getrennt).")
		}
		values = append(values, address)
	}
	return values, nil
}

func (c mailSettings) validate() error {
	if !validTarget(c.Host) || c.Port == 0 || (c.Mode != "tls" && c.Mode != "starttls") {
		return errors.New("SMTP-Server, Port und Verschlüsselung prüfen.")
	}
	if addresses, err := mailAddresses(c.From); err != nil || len(addresses) != 1 {
		return errors.New("Eine gültige Absenderadresse angeben.")
	}
	if _, err := mailAddresses(c.Recipients); err != nil {
		return err
	}
	if strings.ContainsAny(c.User, "\x00\r\n") || len(c.User) > 256 {
		return errors.New("SMTP-Benutzernamen prüfen.")
	}
	return nil
}

func (c mailSettings) scope() []byte {
	return []byte(fmt.Sprintf("smtp:%s:%d:%s:%s", c.Host, c.Port, c.Mode, c.User))
}

func (s sensorEngine) saveMail(ctx context.Context, c mailSettings, password string) error {
	c.Host = strings.TrimSpace(c.Host)
	c.From = strings.TrimSpace(c.From)
	c.User = strings.TrimSpace(c.User)
	if err := c.validate(); err != nil {
		return err
	}
	old, err := readMail(ctx, s.db)
	if err != nil {
		return err
	}
	if c.User != "" {
		if password != "" {
			box, err := s.cipher()
			if err != nil {
				return err
			}
			c.secret = box.Seal(nil, nil, []byte(password), c.scope())
		} else if string(old.scope()) == string(c.scope()) && old.HasPassword {
			c.secret = old.secret
		} else {
			return errors.New("Für diesen SMTP-Zugang ist ein Passwort erforderlich.")
		}
	} else if password != "" {
		return errors.New("Bitte den SMTP-Benutzernamen angeben.")
	}
	c.HasPassword = len(c.secret) > 0
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `WITH saved AS (UPDATE alert_mail SET config=$1,secret=$2 WHERE singleton)
 UPDATE alert_events SET delivery='cancelled' WHERE delivery='pending' AND channel_id=0 AND NOT $3::boolean`, string(raw), c.secret, c.Enabled)
	return err
}

type notification struct {
	id, incident, device, source, rule, channel int64
	notice                                      string
	stage                                       int
	happened                                    time.Time
	title, reason, recipients                   string
	level, attempts                             int
}

func (n notification) message(from string) string {
	state := n.heading()
	subject := strings.Join(strings.Fields("[BorstiMon] "+state+" · "+n.title), " ")
	if title := []rune(subject); len(title) > 180 {
		subject = string(title[:179]) + "…"
	}
	body := fmt.Sprintf("%s\r\n%s\r\n\r\n%s\r\n\r\nZeitpunkt %s\r\n", state, n.title, n.reason, n.happened.Format(time.RFC3339))
	encoded := base64.StdEncoding.EncodeToString([]byte(body))
	var msg strings.Builder
	fmt.Fprintf(&msg, "From: %s\r\nTo: undisclosed-recipients:;\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", from, mime.QEncoding.Encode("UTF-8", subject), time.Now().Format(time.RFC1123Z))
	for len(encoded) > 0 {
		size := min(len(encoded), 76)
		msg.WriteString(encoded[:size] + "\r\n")
		encoded = encoded[size:]
	}
	return msg.String()
}

func (s sensorEngine) deliver(ctx context.Context, c mailSettings, n notification, roots *x509.CertPool) error {
	return s.sendMessage(ctx, c, n.recipients, n.message(c.From), roots)
}

func (s sensorEngine) sendMessage(ctx context.Context, c mailSettings, to, body string, roots *x509.CertPool) error {
	if err := c.validate(); err != nil {
		return err
	}
	recipients, err := mailAddresses(to)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port))))
	if err != nil {
		return errors.New("SMTP-Server nicht erreichbar.")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	end, _ := ctx.Deadline()
	conn.SetDeadline(end)
	config := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12, RootCAs: roots}
	var stream net.Conn = conn
	if c.Mode == "tls" {
		stream = tls.Client(conn, config)
	}
	client, err := smtp.NewClient(stream, c.Host)
	if err != nil {
		return errors.New("SMTP-Verbindung fehlgeschlagen. Port, TLS und Zertifikat prüfen.")
	}
	defer client.Close()
	if c.Mode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok || client.StartTLS(config) != nil {
			return errors.New("STARTTLS fehlgeschlagen. Server und Zertifikat prüfen.")
		}
	}
	if c.User != "" {
		box, err := s.cipher()
		if err != nil {
			return err
		}
		password, err := box.Open(nil, nil, c.secret, c.scope())
		if err != nil {
			return errors.New("SMTP-Passwort erneut speichern.")
		}
		if client.Auth(smtp.PlainAuth("", c.User, string(password), c.Host)) != nil {
			return errors.New("SMTP-Anmeldung fehlgeschlagen. Zugang und AUTH PLAIN prüfen.")
		}
	}
	if client.Mail(c.From) != nil {
		return errors.New("SMTP-Absender abgelehnt.")
	}
	for _, address := range recipients {
		if client.Rcpt(address) != nil {
			return errors.New("SMTP-Empfänger abgelehnt.")
		}
	}
	out, err := client.Data()
	if err != nil {
		return errors.New("SMTP-Server nimmt keine Nachricht an.")
	}
	if _, err = out.Write([]byte(body)); err != nil || out.Close() != nil {
		return errors.New("SMTP-Server hat die Nachricht nicht bestätigt.")
	}
	client.Quit()
	return nil
}

func (s sensorEngine) sendNext(ctx context.Context) (bool, error) {
	return s.sendNextFor(ctx, "", nil)
}

func (s sensorEngine) sendNextFor(ctx context.Context, kind string, transport http.RoundTripper) (bool, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE alert_events e SET delivery='cancelled'
 WHERE e.delivery='pending' AND (
 e.device_id IN (SELECT device_id FROM dependency_status WHERE blocker IS NOT NULL)
 OR NOT EXISTS(SELECT 1 FROM alert_rules WHERE id=e.rule_id)
 OR (e.source<0 AND NOT EXISTS(SELECT 1 FROM ping_sensors WHERE id=-e.source))
 OR (e.source>0 AND NOT EXISTS(SELECT 1 FROM snmp_sensors WHERE id=e.source))
 OR (e.attempts>0 AND EXISTS (SELECT 1 FROM alert_events newer WHERE newer.source=e.source
   AND newer.rule_id=e.rule_id AND newer.channel_id=e.channel_id AND newer.id>e.id AND newer.notice='change' AND newer.incident_id IS DISTINCT FROM e.incident_id)))`)
	if err != nil {
		return false, err
	}
	var n notification
	err = s.db.QueryRowContext(ctx, `WITH candidate AS (
  SELECT e.id FROM alert_events e JOIN devices d ON d.id=e.device_id
  JOIN alert_rules r ON r.id=e.rule_id
  LEFT JOIN alert_channels c ON c.id=e.channel_id
  LEFT JOIN ping_sensors p ON p.id=-e.source
  LEFT JOIN snmp_sensors s ON s.id=e.source
  WHERE ($1='' OR coalesce(c.kind,'mail')=$1) AND e.delivery='pending' AND e.next_try<=now() AND NOT coalesce(s.paused,p.paused,true)
  AND schedule_active(coalesce(s.schedule_id,p.schedule_id),now())
  AND d.id NOT IN (SELECT device_id FROM dependency_status WHERE blocker IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM alert_windows w WHERE w.scope IN ('*','g:'||d.group_name,'d:'||d.id)
   AND now()>=w.starts AND now()<w.ends)
  ORDER BY e.id LIMIT 1 FOR UPDATE OF e SKIP LOCKED)
 UPDATE alert_events e SET next_try=now()+interval '1 minute',attempts=attempts+1
 FROM candidate c WHERE e.id=c.id
 RETURNING e.id,e.happened,e.title,e.reason,e.recipients,e.level,e.attempts,e.channel_id,e.notice,e.stage,
  coalesce(e.incident_id,0),e.device_id,e.source,e.rule_id`, kind).Scan(&n.id, &n.happened, &n.title, &n.reason, &n.recipients, &n.level, &n.attempts, &n.channel, &n.notice, &n.stage, &n.incident, &n.device, &n.source, &n.rule)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	delivery, problem := "sent", ""
	if n.channel == 0 {
		c, readErr := readMail(ctx, s.db)
		if readErr != nil {
			return false, readErr
		}
		if !c.Enabled {
			delivery = "cancelled"
		} else {
			err = s.deliver(ctx, c, n, nil)
		}
	} else {
		c, readErr := s.readChannel(ctx, n.channel, n.id)
		if errors.Is(readErr, sql.ErrNoRows) || readErr == nil && !c.Enabled {
			delivery = "cancelled"
		} else if readErr != nil {
			err = errors.New("Kanalzugang nicht lesbar. Bitte neu speichern.")
		} else {
			err = c.post(ctx, n, transport)
		}
	}
	if err != nil {
		problem = err.Error()
		delivery = "pending"
		if n.attempts >= 5 {
			delivery = "failed"
		}
	}
	_, err = s.db.ExecContext(ctx, `UPDATE alert_events SET delivery=$2,error=$3,
 next_try=now()+interval '1 minute' * least(attempts*attempts,25)
 WHERE id=$1 AND delivery='pending'`, n.id, delivery, problem)
	return true, err
}

func (s sensorEngine) runMail(ctx context.Context, health *activity) {
	var workers sync.WaitGroup
	for _, kind := range []string{"mail", "teams", "telegram", "webhook"} {
		workers.Go(func() { s.runDelivery(ctx, health, kind) })
	}
	workers.Wait()
}

func (s sensorEngine) runDelivery(ctx context.Context, health *activity, kind string) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for ctx.Err() == nil {
			sent, err := s.sendNextFor(ctx, kind, nil)
			health.beat(err)
			if err != nil {
				log.Printf("Benachrichtigungsversand: %v", err)
				break
			}
			if !sent {
				break
			}
		}
	}
}
