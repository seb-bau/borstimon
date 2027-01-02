package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const channelSchema = `
CREATE TABLE IF NOT EXISTS alert_channels(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text NOT NULL UNIQUE,
 kind text NOT NULL CHECK(kind IN ('teams','telegram','webhook')),
 enabled boolean NOT NULL,
 secret bytea NOT NULL
);
ALTER TABLE alert_events
 ADD COLUMN IF NOT EXISTS channel_id bigint NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS channel_name text NOT NULL DEFAULT 'E-Mail',
 ADD COLUMN IF NOT EXISTS notice text NOT NULL DEFAULT 'change',
 ADD COLUMN IF NOT EXISTS stage integer NOT NULL DEFAULT 0;
ALTER TABLE alert_states
 ADD COLUMN IF NOT EXISTS stage integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS notice_at timestamptz;
CREATE INDEX IF NOT EXISTS notices_due ON alert_states(notice_at) WHERE notice_at IS NOT NULL AND acknowledged_at IS NULL;
`

type channelTarget struct {
	URL, Token, Chat string
}

type alertChannel struct {
	ID         int64
	Name, Kind string
	Enabled    bool
	Target     channelTarget
}

var botToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
var chatID = regexp.MustCompile(`^(-?[1-9][0-9]{0,19}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func (t channelTarget) valid(kind string) bool {
	if kind == "telegram" {
		return t.URL == "" && len(t.Token) <= 256 && botToken.MatchString(t.Token) && chatID.MatchString(t.Chat)
	}
	u, err := url.Parse(t.URL)
	if err != nil || len(t.URL) > 4096 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || t.Chat != "" {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	return kind == "teams" && t.Token == "" || kind == "webhook" && (t.Token == "" || len(t.Token) <= 2048 && bearer.MatchString(t.Token))
}

func (c alertChannel) scope() []byte {
	return []byte(fmt.Sprintf("channel:%d:%s", c.ID, c.Kind))
}

func (s sensorEngine) readChannel(ctx context.Context, id, event int64) (alertChannel, error) {
	var c alertChannel
	var secret []byte
	err := s.db.QueryRowContext(ctx, `SELECT id,name,kind,enabled,secret FROM alert_channels WHERE id=$1
 AND ($2::bigint=0 OR EXISTS(SELECT 1 FROM alert_events WHERE id=$2 AND channel_id=$1 AND delivery='pending'))`, id, event).Scan(&c.ID, &c.Name, &c.Kind, &c.Enabled, &secret)
	if err != nil {
		return c, err
	}
	box, err := s.cipher()
	if err != nil {
		return c, err
	}
	if len(secret) < box.Overhead() {
		return c, errors.New("Kanalzugang fehlt.")
	}
	raw, err := box.Open(nil, nil, secret, c.scope())
	if err != nil || json.Unmarshal(raw, &c.Target) != nil || !c.Target.valid(c.Kind) {
		return c, errors.New("Kanalzugang erneut speichern.")
	}
	return c, nil
}

func (s sensorEngine) channelTest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("channel"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Ungültiger Kanal.", 400)
		return
	}
	c, err := s.readChannel(r.Context(), id, 0)
	if err != nil {
		http.Error(w, "Kanal fehlt oder Zugang nicht lesbar.", 400)
		return
	}
	n := notification{level: 3, happened: time.Now(), title: "BorstiMon", reason: "Die Testnachricht wurde zugestellt.", notice: "test"}
	if err = c.post(r.Context(), n, nil); err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) channelSettings(w http.ResponseWriter, r *http.Request) {
	var c alertChannel
	if !decode(w, r, &c) {
		return
	}
	c.Name = strings.TrimSpace(c.Name)
	deleting := r.Method == http.MethodDelete
	replace := c.Target != (channelTarget{})
	if c.ID < 0 || deleting && c.ID == 0 || !deleting && (c.Name == "" || utf8.RuneCountInString(c.Name) > 64 || strings.ContainsAny(c.Name, "\r\n\x00") || (c.Kind != "telegram" && c.Kind != "teams" && c.Kind != "webhook")) {
		http.Error(w, "Bitte Kanaltyp und Namen prüfen.", 400)
		return
	}
	if !deleting && (replace || c.ID == 0) && !c.Target.valid(c.Kind) {
		http.Error(w, "Bitte eine gültige HTTPS-Adresse oder Telegram-Bot-Token und Chat-ID angeben. Bei Änderungen alle Zugangsdaten neu eingeben.", 400)
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72450311)"); err != nil {
		fail(w, err)
		return
	}
	if c.ID != 0 {
		var kind string
		err = tx.QueryRowContext(ctx, "SELECT kind FROM alert_channels WHERE id=$1 FOR UPDATE", c.ID).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !deleting && kind != c.Kind {
			http.Error(w, "Kanal fehlt oder der Typ stimmt nicht überein.", 409)
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
	}
	if deleting {
		rules, err := loadRules(ctx, tx)
		if err != nil {
			fail(w, err)
			return
		}
		for _, rule := range rules {
			if rule.usesChannel(c.ID) {
				http.Error(w, "Der Kanal wird noch in einer Alarmregel verwendet.", 409)
				return
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM alert_channels WHERE id=$1", c.ID)
		if err != nil {
			fail(w, err)
			return
		}
	} else {
		var conflict bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM alert_channels WHERE name=$1 AND id<>$2)", c.Name, c.ID).Scan(&conflict); err != nil {
			fail(w, err)
			return
		}
		if conflict {
			http.Error(w, "Dieser Kanalname ist bereits vergeben.", 409)
			return
		}
		if c.ID == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO alert_channels(name,kind,enabled,secret) VALUES($1,$2,$3,''::bytea) RETURNING id`, c.Name, c.Kind, c.Enabled).Scan(&c.ID)
			if err != nil {
				fail(w, err)
				return
			}
		}
		var secret []byte
		if replace {
			box, err := s.cipher()
			if err != nil {
				fail(w, err)
				return
			}
			raw, _ := json.Marshal(c.Target)
			secret = box.Seal(nil, nil, raw, c.scope())
		}
		_, err = tx.ExecContext(ctx, `UPDATE alert_channels SET name=$2,enabled=$3,secret=coalesce($4,secret) WHERE id=$1`, c.ID, c.Name, c.Enabled, secret)
	}
	if err == nil && (deleting || replace || !c.Enabled) {
		_, err = tx.ExecContext(ctx, "UPDATE alert_events SET delivery='cancelled' WHERE channel_id=$1 AND delivery='pending'", c.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (n notification) heading() string {
	state := []string{"Entwarnung", "Warnung", "Kritisch", "Testnachricht"}[n.level]
	switch n.notice {
	case "escalation":
		return fmt.Sprintf("Eskalationsstufe %d · %s", n.stage, state)
	case "reminder":
		return "Erinnerung · " + state
	}
	return state
}

func (c alertChannel) payload(n notification) (string, []byte) {
	endpoint := c.Target.URL
	heading := "BorstiMon · " + n.heading()
	detail := n.title + "\n" + n.reason + "\n" + n.happened.Format(time.RFC3339)
	var payload any
	switch c.Kind {
	case "telegram":
		endpoint = "https://api.telegram.org/bot" + c.Target.Token + "/sendMessage"
		text := []rune(heading + "\n" + detail)
		payload = map[string]any{"chat_id": c.Target.Chat, "text": string(text[:min(4000, len(text))]), "link_preview_options": map[string]bool{"is_disabled": true}}
	case "teams":
		card := map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.2",
			"body": []any{map[string]any{"type": "TextBlock", "text": heading, "weight": "Bolder", "wrap": true},
				map[string]any{"type": "TextBlock", "text": detail, "wrap": true}}}
		payload = map[string]any{"type": "message", "attachments": []any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card}}}
	case "webhook":
		payload = map[string]any{"event_id": n.id, "incident_id": n.incident, "device_id": n.device, "source": n.source, "rule_id": n.rule,
			"event": n.notice, "stage": n.stage, "level": n.level, "title": n.title, "reason": n.reason, "time": n.happened}
	}
	raw, _ := json.Marshal(payload)
	return endpoint, raw
}

func (c alertChannel) post(ctx context.Context, n notification, transport http.RoundTripper) error {
	endpoint, raw := c.payload(n)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return errors.New("Kanaladresse ungültig.")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Kind == "webhook" && c.Target.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Target.Token)
	}
	client := http.Client{Timeout: 10 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Verbindung fehlgeschlagen. Kanaladresse, TLS und Erreichbarkeit prüfen.")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Kanal hat die Nachricht abgelehnt (HTTP %d).", res.StatusCode)
	}
	if c.Kind == "telegram" {
		var result struct{ OK bool }
		if json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&result) != nil || !result.OK {
			return errors.New("Telegram hat den Versand nicht bestätigt.")
		}
	}
	return nil
}
