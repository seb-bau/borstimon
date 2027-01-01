package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func testSMTP(listener net.Listener, config *tls.Config, mode string) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if mode == "tls" {
		conn = tls.Server(conn, config)
	}
	input := textproto.NewReader(bufio.NewReader(conn))
	fmt.Fprint(conn, "220 local ESMTP\r\n")
	secure := mode == "tls"
	for {
		line, err := input.ReadLine()
		if err != nil {
			return err
		}
		switch {
		case strings.HasPrefix(line, "EHLO "):
			fmt.Fprint(conn, "250-lab\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n")
		case line == "STARTTLS" && !secure:
			fmt.Fprint(conn, "220 Ready\r\n")
			conn = tls.Server(conn, config)
			input = textproto.NewReader(bufio.NewReader(conn))
			secure = true
		case line == "AUTH PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00monitor\x00test")) && secure:
			fmt.Fprint(conn, "235 OK\r\n")
		case line == "MAIL FROM:<alert@example.test>" || line == "RCPT TO:<ops@example.test>":
			fmt.Fprint(conn, "250 OK\r\n")
		case line == "DATA":
			fmt.Fprint(conn, "354 OK\r\n")
			data, err := input.ReadDotBytes()
			if err != nil {
				return err
			}
			msg, err := mail.ReadMessage(strings.NewReader(string(data)))
			if err != nil {
				return err
			}
			body, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, msg.Body))
			if err != nil || !strings.Contains(string(body), "Kritisch") || !strings.Contains(string(body), "Überlastung") || msg.Header.Get("Bcc") != "" {
				return fmt.Errorf("Unerwartete Nachricht")
			}
			fmt.Fprint(conn, "250 OK\r\n")
		case line == "QUIT":
			fmt.Fprint(conn, "221 OK\r\n")
			return nil
		default:
			return fmt.Errorf("Unerwarteter SMTP-Befehl")
		}
	}
}

func TestSMTP(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	service := sensorEngine{key: make([]byte, 32)}
	box, err := service.cipher()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"starttls", "tls"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan error, 1)
			go func() { done <- testSMTP(listener, server.TLS.Clone(), mode) }()
			settings := mailSettings{Mode: mode, Host: "127.0.0.1", Port: uint16(listener.Addr().(*net.TCPAddr).Port), From: "alert@example.test", Recipients: "ops@example.test", User: "monitor"}
			settings.secret = box.Seal(nil, nil, []byte("test"), settings.scope())
			msg := notification{level: 2, title: "CPU\r\nBcc: other@example.test", reason: "Überlastung", happened: time.Now(), recipients: settings.Recipients}
			err = service.deliver(context.Background(), settings, msg, roots)
			if err != nil {
				t.Fatal(err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
