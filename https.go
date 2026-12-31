package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type webConfig struct {
	Host     string `json:"host"`
	Port     uint16 `json:"port"`
	Path     string `json:"path,omitempty"`
	Expected string `json:"expected,omitempty"`
	Warning  int    `json:"warning,omitempty"`
	Critical int    `json:"critical,omitempty"`
}

type webResult struct {
	Code    int        `json:"code,omitempty"`
	Matched *bool      `json:"matched,omitempty"`
	Expires *time.Time `json:"expires,omitempty"`
	Issuer  string     `json:"issuer,omitempty"`
	Warning bool       `json:"warning,omitempty"`
}

func (c *webConfig) validate(kind, address string) error {
	c.Host = strings.ToLower(strings.TrimSpace(c.Host))
	if c.Host == "" {
		c.Host = strings.ToLower(address)
	}
	if !validTarget(c.Host) || c.Port == 0 {
		return errors.New("Gültigen Servernamen und TCP-Port angeben.")
	}
	switch kind {
	case "certificate":
		c.Path, c.Expected = "", ""
		if c.Critical < 0 || c.Warning <= c.Critical || c.Warning > 3650 {
			return errors.New("Die Warnschwelle muss über der kritischen Schwelle liegen. Erlaubt sind 0 bis 3650 Tage.")
		}
	case "content":
		c.Critical, c.Warning = 0, 0
		if c.Path == "" {
			c.Path = "/"
		}
		u, err := url.ParseRequestURI(c.Path)
		if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(c.Path, "/") || strings.HasPrefix(c.Path, "//") || strings.ContainsAny(c.Path, "\\# \t\r\n") || len(c.Path) > 1024 {
			return errors.New("Einen Pfad ab / ohne Leerzeichen oder Fragment angeben (maximal 1024 Byte).")
		}
		if strings.TrimSpace(c.Expected) == "" || strings.ContainsRune(c.Expected, 0) || len(c.Expected) > 1024 {
			return errors.New("Erwarteten Text angeben (maximal 1024 Byte).")
		}
	default:
		return errors.New("Unbekannter HTTPS-Sensor.")
	}
	return nil
}

func (c webConfig) endpoint(host string) string {
	return net.JoinHostPort(host, strconv.Itoa(int(c.Port)))
}

func (c webConfig) target() string {
	authority := c.endpoint(c.Host)
	if c.Port == 443 {
		authority = strings.TrimSuffix(authority, ":443")
	}
	return "https://" + authority + c.Path
}

func webProblem(err error) string {
	var hostname x509.HostnameError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var network net.Error
	var verification *tls.CertificateVerificationError
	switch {
	case errors.As(err, &hostname):
		return "Der Servername passt nicht zum Zertifikat."
	case errors.As(err, &authority):
		return "Die Zertifikatskette ist nicht vertrauenswürdig."
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		if invalid.Cert != nil && time.Now().Before(invalid.Cert.NotBefore) {
			return "Ein Zertifikat der Kette ist noch nicht gültig."
		}
		return "Ein Zertifikat der Kette ist abgelaufen."
	case errors.As(err, &verification):
		return "Zertifikatsprüfung fehlgeschlagen."
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return "Zeitüberschreitung bei der HTTPS-Prüfung."
	default:
		return "HTTPS-Verbindung fehlgeschlagen. Adresse, Port und TLS prüfen."
	}
}

func certificateReading(cert *x509.Certificate, now time.Time, c webConfig, err error) reading {
	r := reading{at: now, web: &webResult{}}
	if err != nil {
		r.problem = webProblem(err)
	}
	if cert == nil {
		if err == nil {
			r.problem = "Der Server liefert kein Zertifikat."
		}
		return r
	}
	days := cert.NotAfter.Sub(now).Hours() / 24
	r.in = &days
	r.web.Expires = &cert.NotAfter
	r.web.Issuer = strings.ReplaceAll(cert.Issuer.CommonName, "\x00", "")
	if r.problem == "" {
		switch {
		case days <= 0:
			r.problem = "Das Zertifikat ist abgelaufen."
		case days <= float64(c.Critical):
			r.problem = "Die Restlaufzeit des Zertifikats ist kritisch."
		case days <= float64(c.Warning):
			r.web.Warning = true
		}
	}
	return r
}

func checkCertificate(ctx context.Context, address string, c webConfig, config *tls.Config) reading {
	dialer := tls.Dialer{Config: config}
	conn, err := dialer.DialContext(ctx, "tcp", c.endpoint(address))
	var leaf *x509.Certificate
	if err != nil {
		var verification *tls.CertificateVerificationError
		if errors.As(err, &verification) && len(verification.UnverifiedCertificates) > 0 {
			leaf = verification.UnverifiedCertificates[0]
		}
	} else {
		defer conn.Close()
		chain := conn.(*tls.Conn).ConnectionState().PeerCertificates
		if len(chain) > 0 {
			leaf = chain[0]
		}
	}
	return certificateReading(leaf, time.Now(), c, err)
}

const maxWebBody = 2 << 20

func checkContent(ctx context.Context, address string, c webConfig, config *tls.Config) reading {
	r := reading{web: &webResult{}}
	transport := &http.Transport{
		TLSClientConfig:        config,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", c.endpoint(address))
		},
	}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 || req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, via[0].URL.Host) || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.target(), nil)
	if err != nil {
		r.at = time.Now()
		r.problem = "Ungültiger HTTPS-Pfad."
		return r
	}
	req.Header.Set("User-Agent", "BorstiMon")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		r.at = time.Now()
		r.problem = webProblem(err)
		return r
	}
	defer resp.Body.Close()
	r.web.Code = resp.StatusCode
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxWebBody+1))
	r.at = time.Now()
	if err != nil {
		r.problem = "Die HTTPS-Antwort konnte nicht vollständig gelesen werden."
		if ctx.Err() != nil {
			r.problem = webProblem(ctx.Err())
		}
		return r
	}
	ms := float64(r.at.Sub(start)) / float64(time.Millisecond)
	r.in = &ms
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		r.problem = fmt.Sprintf("Weiterleitung nicht verfolgt (HTTP %d). Ziel und Weiterleitungskette prüfen.", resp.StatusCode)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		r.problem = fmt.Sprintf("Unerwarteter HTTP-Status %d.", resp.StatusCode)
	case len(data) > maxWebBody:
		r.problem = "Die Antwort überschreitet 2 MiB."
	default:
		found := bytes.Contains(data, []byte(c.Expected))
		r.web.Matched = &found
		if !found {
			r.problem = "Der erwartete Text fehlt in der HTTPS-Antwort."
		}
	}
	return r
}

func measureWeb(ctx context.Context, address, kind string, c webConfig, roots *x509.CertPool) reading {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	config := &tls.Config{ServerName: c.Host, RootCAs: roots, MinVersion: tls.VersionTLS12}
	if kind == "certificate" {
		return checkCertificate(ctx, address, c, config)
	}
	return checkContent(ctx, address, c, config)
}
