package main

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type result struct {
	Min, Avg, Max *float64
	Loss          *float64
	Problem       string
}

var (
	hostLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	packets   = regexp.MustCompile(`(?m)^(\d+) packets transmitted, (\d+) received,`)
	times     = regexp.MustCompile(`(?m)^rtt min/avg/max/mdev = ([0-9.]+)/([0-9.]+)/([0-9.]+)/`)
)

func validTarget(address string) bool {
	if len(address) == 0 || len(address) > 253 {
		return false
	}
	if ip, err := netip.ParseAddr(address); err == nil {
		ip = ip.Unmap()
		return ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast() && ip.String() != "255.255.255.255"
	}
	if strings.Trim(address, "0123456789.") == "" {
		return false
	}
	for _, part := range strings.Split(strings.TrimSuffix(address, "."), ".") {
		if !hostLabel.MatchString(part) {
			return false
		}
	}
	return true
}

func parsePing(output string) result {
	counts := packets.FindStringSubmatch(output)
	invalid := result{Problem: "Unvollständige Ping-Ausgabe"}
	if counts == nil || counts[1] != "3" {
		return invalid
	}
	received, err := strconv.Atoi(counts[2])
	if err != nil || received > 3 {
		return invalid
	}
	loss := float64(3-received) * 100 / 3
	if received == 0 {
		return result{Loss: &loss, Problem: "Keine Antwort"}
	}
	match := times.FindStringSubmatch(output)
	if match == nil {
		return invalid
	}
	var latency [3]float64
	for i, s := range match[1:] {
		latency[i], err = strconv.ParseFloat(s, 64)
		if err != nil {
			return invalid
		}
	}
	return result{Min: &latency[0], Avg: &latency[1], Max: &latency[2], Loss: &loss}
}

func runPing(ctx context.Context, address string) result {
	if !validTarget(address) {
		return result{Problem: "Ungültiges Ziel"}
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ping", "-n", "-q", "-c", "3", "-i", "0.3", "-W", "1", "-w", "4", "--", address)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return result{Problem: "Zeitüberschreitung beim Ping"}
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return result{Problem: "iputils-ping konnte nicht gestartet werden"}
		}
		if exit.ExitCode() != 1 {
			text := string(out)
			switch {
			case strings.Contains(text, "Operation not permitted"), strings.Contains(text, "Permission denied"):
				return result{Problem: "Keine Berechtigung für ICMP"}
			case strings.Contains(text, "Name or service not known"), strings.Contains(text, "name resolution"):
				return result{Problem: "DNS-Auflösung fehlgeschlagen"}
			default:
				return result{Problem: "Ping fehlgeschlagen. Ziel und Netzwerk prüfen."}
			}
		}
	}
	return parsePing(string(out))
}
