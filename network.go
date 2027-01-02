package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	dns "golang.org/x/net/dns/dnsmessage"
)

type networkConfig struct {
	Port     uint16 `json:"port"`
	Name     string `json:"name,omitempty"`
	Record   string `json:"record,omitempty"`
	Expected string `json:"expected,omitempty"`
}

func (c *networkConfig) validate(kind string) error {
	if c.Port == 0 {
		return errors.New("Port von 1 bis 65535 angeben.")
	}
	if kind == "tcp" && *c == (networkConfig{Port: c.Port}) {
		return nil
	}
	if kind != "dns" || c.Record != "A" && c.Record != "AAAA" {
		return errors.New("TCP-Port oder DNS mit A oder AAAA wählen.")
	}
	c.Name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(c.Name)), ".")
	if !validTarget(c.Name) || strings.HasSuffix(c.Name, ".") || net.ParseIP(c.Name) != nil {
		return errors.New("Einen gültigen DNS-Namen eingeben.")
	}
	c.Expected = strings.TrimSpace(c.Expected)
	if c.Expected != "" {
		ip, err := netip.ParseAddr(c.Expected)
		if err != nil || ip.Zone() != "" || ip.Is4() != (c.Record == "A") {
			return errors.New("Die erwartete IP-Adresse muss zum DNS-Eintragstyp passen.")
		}
		c.Expected = ip.String()
	}
	return nil
}

func (c networkConfig) target() string {
	port := strconv.Itoa(int(c.Port))
	if c.Name == "" {
		return port
	}
	return c.Name + " · " + c.Record + " · Port " + port
}

func (c networkConfig) label() string {
	if c.Name == "" {
		return "TCP-Port " + c.target()
	}
	return "DNS · " + c.target()
}

func measureNetwork(ctx context.Context, address, kind string, c networkConfig) reading {
	r := reading{at: time.Now()}
	if err := c.validate(kind); err != nil {
		r.problem = err.Error()
		return r
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	target := net.JoinHostPort(address, strconv.Itoa(int(c.Port)))
	start := time.Now()
	if kind == "tcp" {
		conn, err := new(net.Dialer).DialContext(ctx, "tcp", target)
		if err != nil {
			r.problem = "TCP-Verbindung fehlgeschlagen. Port und Erreichbarkeit prüfen."
			if errors.Is(err, context.DeadlineExceeded) {
				r.problem = "Zeitüberschreitung beim TCP-Verbindungsaufbau."
			}
			return r
		}
		defer conn.Close()
	} else {
		answers, err := c.lookup(ctx, target)
		if err != nil {
			r.problem = err.Error()
			return r
		}
		r.answer = strings.Join(answers[:min(len(answers), 8)], ", ")
		if len(answers) > 8 {
			r.answer += fmt.Sprintf(" und %d weitere", len(answers)-8)
		}
		if c.Expected != "" && !slices.Contains(answers, c.Expected) {
			r.problem = "Erwartete IP-Adresse " + c.Expected + " fehlt in der DNS-Antwort."
		}
	}
	elapsed := float64(time.Since(start)) / float64(time.Millisecond)
	r.in = &elapsed
	return r
}

func dnsExchange(ctx context.Context, network, target string, query []byte) ([]byte, error) {
	conn, err := new(net.Dialer).DialContext(ctx, network, target)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err = conn.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	if network == "tcp" {
		query = append(binary.BigEndian.AppendUint16(nil, uint16(len(query))), query...)
	}
	if _, err = conn.Write(query); err != nil {
		return nil, err
	}
	if network == "tcp" {
		var length uint16
		if err = binary.Read(conn, binary.BigEndian, &length); err != nil {
			return nil, err
		}
		packet := make([]byte, length)
		_, err = io.ReadFull(conn, packet)
		return packet, err
	}
	packet := make([]byte, 65535)
	n, err := conn.Read(packet)
	return packet[:n], err
}

func (c networkConfig) lookup(ctx context.Context, target string) ([]string, error) {
	var id [2]byte
	rand.Read(id[:])
	name, err := dns.NewName(c.Name + ".")
	if err != nil {
		return nil, errors.New("Ungültiger DNS-Name.")
	}
	q := dns.Question{Name: name, Type: dns.TypeA, Class: dns.ClassINET}
	if c.Record == "AAAA" {
		q.Type = dns.TypeAAAA
	}
	query := dns.Message{Header: dns.Header{ID: binary.BigEndian.Uint16(id[:]), RecursionDesired: true}, Questions: []dns.Question{q}}
	raw, err := query.Pack()
	if err != nil {
		return nil, errors.New("DNS-Anfrage konnte nicht erstellt werden.")
	}
	invalid := errors.New("Ungültige oder unvollständige DNS-Antwort.")
	for _, network := range []string{"udp", "tcp"} {
		data, err := dnsExchange(ctx, network, target, raw)
		if err != nil {
			return nil, errors.New("DNS-Server antwortet nicht. Adresse und Port prüfen.")
		}
		var parser dns.Parser
		h, err := parser.Start(data)
		if err != nil || h.ID != query.ID || !h.Response || h.OpCode != 0 {
			return nil, invalid
		}
		if h.Truncated && network == "udp" {
			continue
		}
		questions, err := parser.AllQuestions()
		if h.Truncated || err != nil || len(questions) != 1 || questions[0].Type != q.Type || questions[0].Class != q.Class || !strings.EqualFold(questions[0].Name.String(), q.Name.String()) {
			return nil, invalid
		}
		switch h.RCode {
		case dns.RCodeNameError:
			return nil, errors.New("DNS-Name nicht gefunden (NXDOMAIN).")
		case dns.RCodeRefused:
			return nil, errors.New("DNS-Server lehnt die Anfrage ab (REFUSED).")
		case dns.RCodeSuccess:
		default:
			return nil, fmt.Errorf("DNS-Server meldet Fehlercode %d.", h.RCode)
		}
		records, err := parser.AllAnswers()
		if err != nil {
			return nil, invalid
		}
		return addressAnswers(q, records)
	}
	return nil, invalid
}

func addressAnswers(q dns.Question, records []dns.Resource) ([]string, error) {
	aliases := map[string]string{}
	addresses := map[string][]string{}
	for _, rr := range records {
		if rr.Header.Class != dns.ClassINET {
			continue
		}
		name := strings.ToLower(rr.Header.Name.String())
		switch data := rr.Body.(type) {
		case *dns.CNAMEResource:
			aliases[name] = strings.ToLower(data.CNAME.String())
		case *dns.AResource:
			if q.Type == dns.TypeA {
				addresses[name] = append(addresses[name], netip.AddrFrom4(data.A).String())
			}
		case *dns.AAAAResource:
			if q.Type == dns.TypeAAAA {
				addresses[name] = append(addresses[name], netip.AddrFrom16(data.AAAA).String())
			}
		}
	}
	name := strings.ToLower(q.Name.String())
	for range len(aliases) + 1 {
		if len(addresses[name]) > 0 {
			return addresses[name], nil
		}
		name = aliases[name]
		if name == "" {
			break
		}
	}
	return nil, errors.New("DNS-Antwort enthält keine passende IP-Adresse.")
}
