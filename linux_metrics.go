package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

var linuxCommands = map[string]string{
	"ssh_cpu":     "head -n 1 /proc/stat && sleep 1 && head -n 1 /proc/stat",
	"ssh_ram":     "cat /proc/meminfo",
	"ssh_disk":    "LC_ALL=C df -B1 -x tmpfs -x devtmpfs --output=size,used,target",
	"ssh_service": "export LC_ALL=C SYSTEMD_COLORS=0; systemctl list-units --type=service --all --no-pager --no-legend --plain --full && systemctl list-unit-files --type=service --no-pager --no-legend --full",
}

type linuxMetric struct {
	Target, Name, State string
	Capacity            float64
	sample              reading
}

type limitedOutput struct{ data bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 2<<20 {
		return 0, errors.New("SSH-Ausgabe zu groß")
	}
	return b.data.Write(p)
}

func linuxQuery(client *ssh.Client, kind string) ([]linuxMetric, error) {
	command, ok := linuxCommands[kind]
	if !ok {
		return nil, errors.New("Unbekannter SSH-Sensor")
	}
	session, err := client.NewSession()
	if err != nil {
		return nil, errors.New("SSH-Sitzung nicht verfügbar")
	}
	defer session.Close()
	var output limitedOutput
	session.Stdout = &output
	if session.Run(command) != nil {
		if kind == "ssh_service" {
			return nil, errors.New("systemd-Dienste nicht lesbar. systemctl und Leserechte prüfen.")
		}
		return nil, errors.New("Linux-Messwerte nicht lesbar. SSH-Zugang und benötigte Befehle prüfen.")
	}
	return parseLinux(kind, output.data.String())
}

func cpuCounters(line string) (uint64, uint64, bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	var total, idle uint64
	for i, field := range fields[1:min(len(fields), 9)] {
		n, err := strconv.ParseUint(field, 10, 60)
		if err != nil {
			return 0, 0, false
		}
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return total, idle, true
}

func cpuPercent(lines []string) (float64, bool) {
	if len(lines) != 2 {
		return 0, false
	}
	a, x, ok := cpuCounters(lines[0])
	b, y, valid := cpuCounters(lines[1])
	if !ok || !valid || b <= a || y < x || y-x > b-a {
		return 0, false
	}
	return 100 * float64((b-a)-(y-x)) / float64(b-a), true
}

func memoryBytes(lines []string) (uint64, uint64, bool) {
	values := map[string]uint64{}
	for _, line := range lines {
		parts := strings.Fields(line)
		if len(parts) != 3 || parts[2] != "kB" {
			continue
		}
		if n, err := strconv.ParseUint(parts[1], 10, 54); err == nil {
			values[parts[0]] = n * 1024
		}
	}
	total := values["MemTotal:"]
	available, ok := values["MemAvailable:"]
	if !ok || total == 0 || available > total {
		return 0, 0, false
	}
	return total, total - available, true
}

func storageMetric(target, name string, total, used uint64) linuxMetric {
	size, taken := float64(total), float64(used)
	value := taken / size * 100
	return linuxMetric{Target: target, Name: name, Capacity: size, sample: reading{capacity: &size, used: &taken, in: &value}}
}

var dfLine = regexp.MustCompile(`^\s*([0-9]+)\s+([0-9]+)\s+(/.*)$`)

func parseLinux(kind, raw string) ([]linuxMetric, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return nil, errors.New("Ungültige SSH-Ausgabe")
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	var metrics []linuxMetric
	seen := map[string]bool{}
	switch kind {
	case "ssh_cpu":
		if value, ok := cpuPercent(lines); ok {
			metrics = append(metrics, linuxMetric{Target: "all", Name: "CPU-Auslastung", sample: reading{in: &value}})
		}
	case "ssh_ram":
		if total, used, ok := memoryBytes(lines); ok {
			metrics = append(metrics, storageMetric("ram", "Arbeitsspeicher", total, used))
		}
	case "ssh_disk":
		for _, line := range lines {
			fields := dfLine.FindStringSubmatch(line)
			if fields == nil || seen[fields[3]] {
				continue
			}
			size, e1 := strconv.ParseUint(fields[1], 10, 64)
			used, e2 := strconv.ParseUint(fields[2], 10, 64)
			if e1 != nil || e2 != nil || size == 0 || used > size {
				continue
			}
			seen[fields[3]] = true
			metrics = append(metrics, storageMetric(fields[3], fields[3], size, used))
		}
	case "ssh_service":
		for _, line := range lines {
			fields := strings.Fields(line)
			if len(fields) < 2 || !strings.HasSuffix(fields[0], ".service") || strings.HasSuffix(fields[0], "@.service") || seen[fields[0]] {
				continue
			}
			if fields[1] == "alias" || fields[1] == "not-found" {
				continue
			}
			state, status, value := "Inaktiv", 2, 0.0
			if len(fields) >= 4 {
				switch fields[2] {
				case "active", "reloading", "refreshing":
					state, status, value = "Aktiv", 1, 100
				case "failed":
					state, status = "Fehlgeschlagen", 3
				case "activating":
					state, status = "Startet", 4
				case "deactivating":
					state, status = "Stoppt", 5
				}
			}
			seen[fields[0]] = true
			metrics = append(metrics, linuxMetric{Target: fields[0], Name: fields[0], State: state, sample: reading{in: &value, status: status}})
		}
	}
	if len(metrics) == 0 {
		return nil, errors.New("Keine gültigen Linux-Messwerte für diesen Sensor verfügbar.")
	}
	return metrics, nil
}

func (s sensorEngine) pollLinux(ctx context.Context, id int64, jobs []sensorJob) error {
	network, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client, err := s.sshClient(network, id)
	if client != nil {
		defer client.Close()
	}
	batches := map[string][]sensorJob{}
	for _, job := range jobs {
		batches[job.kind] = append(batches[job.kind], job)
	}
	for kind, batch := range batches {
		problem := err
		results := map[string]reading{}
		if problem == nil {
			var metrics []linuxMetric
			metrics, problem = linuxQuery(client, kind)
			for _, metric := range metrics {
				results[metric.Target] = metric.sample
			}
		}
		now := time.Now()
		for _, job := range batch {
			sample, ok := results[job.target]
			if problem != nil {
				sample.problem = problem.Error()
			} else if !ok {
				sample.problem = fmt.Sprintf("Messziel %s nicht mehr gefunden.", job.label)
			}
			sample.at = now
			if saveErr := s.save(ctx, job, sample); saveErr != nil {
				return saveErr
			}
		}
	}
	return nil
}
