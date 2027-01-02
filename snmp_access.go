package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	snmp "github.com/gosnmp/gosnmp"
)

type snmpAccess struct {
	Version         string
	Port            uint16
	Community       string
	User            string
	Context         string
	Auth            string
	AuthPassword    string
	Privacy         string
	PrivacyPassword string
}

var authProtocols = map[string]snmp.SnmpV3AuthProtocol{
	"SHA": snmp.SHA, "SHA224": snmp.SHA224, "SHA256": snmp.SHA256, "SHA384": snmp.SHA384, "SHA512": snmp.SHA512,
}
var privacyProtocols = map[string]snmp.SnmpV3PrivProtocol{
	"none": snmp.NoPriv, "AES": snmp.AES, "AES192": snmp.AES192, "AES256": snmp.AES256,
}

func (a *snmpAccess) validate() error {
	if a.Port == 0 {
		return errors.New("UDP-Port von 1 bis 65535 angeben.")
	}
	if a.Version == "" {
		a.Version = "2c"
	}
	switch a.Version {
	case "2c":
		if strings.TrimSpace(a.Community) == "" || len(a.Community) > 255 || *a != (snmpAccess{Version: "2c", Port: a.Port, Community: a.Community}) {
			return errors.New("Für SNMPv2c nur eine Lese-Community angeben (maximal 255 Byte).")
		}
	case "3":
		if a.Community != "" || strings.TrimSpace(a.User) == "" || len(a.User) > 32 || len(a.Context) > 32 || strings.ContainsAny(a.User+a.Context, "\r\n\x00") {
			return errors.New("Für SNMPv3 einen Benutzernamen und optional einen Kontext angeben (je maximal 32 Byte).")
		}
		validPassword := func(value string) bool {
			return len(value) >= 8 && len(value) <= 255 && !strings.ContainsRune(value, 0)
		}
		if authProtocols[a.Auth] == 0 || !validPassword(a.AuthPassword) {
			return errors.New("SHA-Verfahren und Authentifizierungspasswort mit 8 bis 255 Byte angeben.")
		}
		if privacyProtocols[a.Privacy] == 0 || a.Privacy == "none" && a.PrivacyPassword != "" || a.Privacy != "none" && !validPassword(a.PrivacyPassword) {
			return errors.New("Bei Verschlüsselung AES-Verfahren und Passwort mit 8 bis 255 Byte angeben. Ohne Verschlüsselung das Feld leer lassen.")
		}
	default:
		return errors.New("Bitte SNMPv2c oder SNMPv3 wählen.")
	}
	return nil
}

func (a snmpAccess) connect(ctx context.Context, address string) (*snmp.GoSNMP, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	client := &snmp.GoSNMP{Context: ctx, Target: address, Port: a.Port, Community: a.Community, Version: snmp.Version2c, Timeout: 1200 * time.Millisecond, Retries: 1}
	if a.Version == "3" {
		client.Version = snmp.Version3
		client.SecurityModel = snmp.UserSecurityModel
		client.ContextName = a.Context
		client.MsgFlags = snmp.AuthPriv
		if a.Privacy == "none" {
			client.MsgFlags = snmp.AuthNoPriv
		}
		client.SecurityParameters = &snmp.UsmSecurityParameters{
			UserName: a.User, AuthenticationProtocol: authProtocols[a.Auth], AuthenticationPassphrase: a.AuthPassword,
			PrivacyProtocol: privacyProtocols[a.Privacy], PrivacyPassphrase: a.PrivacyPassword,
		}
	}
	if err := client.Connect(); err != nil {
		return nil, err
	}
	return client, nil
}

func (s sensorEngine) sealAccess(a snmpAccess, scope string) ([]byte, error) {
	box, err := s.cipher()
	if err != nil {
		return nil, err
	}
	data := []byte(a.Community)
	if a.Version == "3" {
		scope = "snmp3:" + scope
		data, err = json.Marshal(a)
		if err != nil {
			return nil, err
		}
	}
	return box.Seal(nil, nil, data, []byte(scope)), nil
}

func (s sensorEngine) openAccess(version string, port uint16, secret []byte, scope string) (snmpAccess, error) {
	var a snmpAccess
	box, err := s.cipher()
	if err != nil {
		return a, err
	}
	if version == "3" {
		scope = "snmp3:" + scope
	}
	if len(secret) < box.Overhead() {
		return a, errRead
	}
	data, err := box.Open(nil, nil, secret, []byte(scope))
	if err != nil {
		return a, errRead
	}
	if version == "3" {
		if json.Unmarshal(data, &a) != nil || a.Version != version || a.Port != port {
			return snmpAccess{}, errRead
		}
	} else {
		a = snmpAccess{Version: version, Port: port, Community: string(data)}
	}
	return a, a.validate()
}
