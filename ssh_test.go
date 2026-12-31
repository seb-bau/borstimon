package main

import (
	"strings"
	"testing"
)

func TestLinuxCPU(t *testing.T) {
	metrics, err := parseLinux("ssh_cpu", "cpu 100 0 0 0 0 0 0 0 10 0\ncpu 110 0 10 60 10 0 5 5 20 0\n")
	if err != nil || len(metrics) != 1 || *metrics[0].sample.in != 30 {
		t.Fatal(metrics, err)
	}
	for _, raw := range []string{"cpu 1 2 3 4", "cpu 1 2 3 4\ncpu 1 2 3 4", "cpu 1 2 3 4\ncpu 0 0 0 0", "invalid\ncpu 2 3 4 5"} {
		if _, err := parseLinux("ssh_cpu", raw); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestLinuxStorage(t *testing.T) {
	metrics, err := parseLinux("ssh_ram", "MemTotal: 1024 kB\nMemFree: 64 kB\nMemAvailable: 256 kB\n")
	if err != nil || len(metrics) != 1 || *metrics[0].sample.in != 75 || metrics[0].Capacity != 1048576 || *metrics[0].sample.used != 786432 {
		t.Fatal(metrics, err)
	}
	for _, raw := range []string{"MemTotal: 1024 kB", "MemTotal: 10 kB\nMemAvailable: 20 kB", "MemAvailable: 10 kB"} {
		if _, err := parseLinux("ssh_ram", raw); err == nil {
			t.Fatal(raw)
		}
	}
	metrics, err = parseLinux("ssh_disk", " 1B-blocks Used Mounted on\n  400  100 /daten mit Leerzeichen\n0 0 /leer\n10 20 /falsch\n100 0 /\n")
	if err != nil || len(metrics) != 2 || metrics[0].Target != "/daten mit Leerzeichen" || *metrics[0].sample.in != 25 || *metrics[1].sample.in != 0 {
		t.Fatal(metrics, err)
	}
}

func TestLinuxServices(t *testing.T) {
	raw := `ssh.service loaded active running SSH
broken.service loaded failed failed Test
startup.service loaded activating start Test
ssh.service enabled enabled
other.service disabled enabled
alias.service alias -
example@.service disabled enabled`
	metrics, err := parseLinux("ssh_service", raw)
	if err != nil || len(metrics) != 4 {
		t.Fatal(metrics, err)
	}
	for i, status := range []int{1, 3, 4, 2} {
		sample := metrics[i].sample
		if sample.status != status || (*sample.in == 100) != (status == 1) {
			t.Fatal(metrics[i])
		}
	}
}

func TestSSHValidation(t *testing.T) {
	for _, login := range []sshLogin{{User: "monitor"}, {Password: "test"}, {User: "monitor", PrivateKey: "invalid"}, {User: "monitor", Password: "abc", PrivateKey: "xyz"}} {
		if _, err := login.method(); err == nil {
			t.Fatal("Ungültige Zugangsdaten akzeptiert")
		}
	}
	if _, err := (sshLogin{User: "monitor", Password: "test"}).method(); err != nil {
		t.Fatal(err)
	}
	var output limitedOutput
	if _, err := output.Write([]byte(strings.Repeat("x", 2<<20+1))); err == nil {
		t.Fatal("Ausgabelimit fehlt")
	}
}
