package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func (a availability) coverage() float64 {
	observed := a.Up + a.Down
	if observed+a.Unknown == 0 {
		return 0
	}
	return 100 * observed / (observed + a.Unknown)
}

func csvName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed != "" && strings.ContainsAny(trimmed[:1], "=+-@") || strings.HasPrefix(name, "\t") || strings.HasPrefix(name, "\r") || strings.HasPrefix(name, "\n") {
		return "'" + name
	}
	return name
}

func (r slaReport) csv() []byte {
	var content bytes.Buffer
	content.WriteString("\ufeff")
	writer := csv.NewWriter(&content)
	writer.Comma = ';'
	writer.UseCRLF = true
	writer.Write([]string{"Von", "Bis (exklusiv)", "Gruppe", "Gerät", "Sensor", "Quelle", "Verfügbarkeit (%)", "Ziel (%)", "SLA", "Messabdeckung (%)", "Verfügbar (s)", "Ausfall (s)", "Erlaubter Ausfall (s)", "Wartung (s)", "Ohne Messung (s)", "Ausfälle", "Längster Ausfall (s)", "Letzter Ausfall ab", "Letzter Ausfall bis"})
	stamp := func(at *time.Time) string {
		if at == nil {
			return ""
		}
		return at.In(reportZone).Format(time.RFC3339)
	}
	for _, row := range r.Rows {
		rate := ""
		if row.Rate != nil {
			rate = decimal(*row.Rate)
		}
		writer.Write([]string{stamp(&r.Start), stamp(&r.End), csvName(row.Group), csvName(row.Name), csvName(row.Label), strconv.FormatInt(row.Source, 10), rate, decimal(r.Target), row.Status, decimal(row.coverage()), decimal(row.Up), decimal(row.Down), decimal(row.Budget), decimal(row.Maintenance), decimal(row.Unknown), strconv.Itoa(row.Count), decimal(row.Longest), stamp(row.LastStart), stamp(row.LastEnd)})
	}
	writer.Flush()
	return content.Bytes()
}

type reportPage struct{ bytes.Buffer }

func pdfLiteral(s string) string {
	var out strings.Builder
	for _, c := range s {
		switch c {
		case '(', ')', '\\':
			out.WriteByte('\\')
			out.WriteRune(c)
		case '–':
			out.WriteByte(150)
		case '…':
			out.WriteByte(133)
		case '€':
			out.WriteByte(128)
		default:
			if c >= 32 && c < 127 || c >= 160 && c <= 255 {
				out.WriteByte(byte(c))
			} else {
				out.WriteByte('?')
			}
		}
	}
	return out.String()
}

func (p *reportPage) text(x, y, size, width int, bold bool, color, value string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	chars := []rune(value)
	maxWidth := width * 100 / size
	units := 0
	for i, c := range chars {
		weight := 62
		if strings.ContainsRune("ilj.:,() /", c) {
			weight = 35
		} else if strings.ContainsRune("mWMw@%ÜÖÄ", c) {
			weight = 98
		} else if c >= 'A' && c <= 'Z' {
			weight = 78
		}
		units += weight
		if units > maxWidth-80 {
			value = string(chars[:i]) + "…"
			break
		}
	}
	fmt.Fprintf(p, "BT /%s %d Tf %s rg %d %d Td (%s) Tj ET\n", font, size, color, x, 595-y, pdfLiteral(value))
}

func (p *reportPage) box(x, y, w, h int, color string) {
	fmt.Fprintf(p, "%s rg %d %d %d %d re f\n", color, x, 595-y-h, w, h)
}

func (r slaReport) pdfPage(number, pages int, rows []reportRow) []byte {
	var p reportPage
	const ink = "0.09 0.14 0.24"
	const gray = "0.31 0.38 0.48"
	const accent = "0.31 0.28 0.85"
	const white = "1 1 1"
	p.box(0, 0, 842, 72, ink)
	p.box(0, 0, 9, 72, accent)
	p.text(30, 31, 18, 430, true, white, "BorstiMon   /   Verfügbarkeit und SLA")
	p.text(30, 54, 10, 530, false, white, r.periodLabel()+"   ·   Europe/Berlin")
	p.text(638, 32, 14, 180, true, white, "SLA-Ziel   "+decimal(r.Target)+" %")
	p.text(638, 53, 10, 180, false, white, fmt.Sprintf("Seite %d von %d", number, pages))
	for i, kpi := range [][2]string{
		{"Verfügbarkeit", r.Total.percentage()},
		{"Ausfallzeit gesamt", elapsed(r.Total.Down)},
		{"SLA erreicht", strconv.Itoa(r.Met)},
		{"SLA verfehlt", strconv.Itoa(r.Missed)},
		{"Ohne Daten", strconv.Itoa(r.Empty)},
	} {
		x := 30 + i*157
		p.box(x, 86, 149, 48, "0.95 0.96 1")
		p.text(x+10, 103, 9, 132, false, gray, kpi[0])
		p.text(x+10, 123, 14, 132, true, accent, kpi[1])
	}
	xs := []int{34, 202, 353, 443, 528, 614, 688, 747, 818}
	for i, s := range []string{"Gerät / Gruppe", "Sensor", "Verfügbar", "Abdeckung", "Ausfallzeit", "Budget", "Ausfälle", "SLA"} {
		p.text(xs[i], 156, 9, xs[i+1]-3-xs[i], true, gray, s)
	}
	for i, row := range rows {
		y := 164 + i*28
		if i%2 == 0 {
			p.box(30, y, 782, 28, "0.965 0.973 0.988")
		}
		p.text(xs[0], y+12, 9, 165, true, ink, row.Name)
		p.text(xs[0], y+23, 8, 165, false, gray, row.Group)
		p.text(xs[1], y+12, 9, 148, false, ink, row.Label)
		p.text(xs[1], y+23, 8, 148, false, gray, fmt.Sprintf("Quelle %d", row.Source))
		color := gray
		if row.Status == "Erreicht" {
			color = "0.02 0.42 0.31"
		} else if row.Status == "Verfehlt" {
			color = "0.74 0.08 0.2"
		}
		for j, v := range []string{row.percentage(), decimal(row.coverage()) + " %", elapsed(row.Down), elapsed(row.Budget), strconv.Itoa(row.Count)} {
			p.text(xs[j+2], y+17, 9, xs[j+3]-xs[j+2]-2, false, ink, v)
		}
		p.text(xs[7], y+17, 9, 70, true, color, row.Status)
	}
	if len(rows) == 0 {
		p.text(34, 192, 11, 760, false, gray, "Keine Sensoren für diese Auswahl.")
	}
	p.box(30, 536, 782, 1, "0.84 0.87 0.93")
	p.text(30, 554, 9, 790, false, gray, "SLA je Sensor auf Basis der gemessenen Zeit. Wartung und Zeiten ohne Messwerte sind ausgenommen.")
	p.text(30, 570, 9, 790, false, gray, "Abdeckung = Messzeit im Zeitraum ohne Wartung. Zeitangaben in Stunden:Minuten:Sekunden. Ende exklusiv.")
	return p.Bytes()
}

func (r slaReport) pdf() []byte {
	const perPage = 13
	pages := max(1, (len(r.Rows)+perPage-1)/perPage)
	var file bytes.Buffer
	file.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := []int{0}
	object := func(body string) {
		offsets = append(offsets, file.Len())
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", len(offsets)-1, body)
	}
	object("<< /Type /Catalog /Pages 2 0 R >>")
	var kids strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 5+i*2)
	}
	object(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, kids.String()))
	for _, font := range []string{"Helvetica", "Helvetica-Bold"} {
		object("<< /Type /Font /Subtype /Type1 /BaseFont /" + font + " /Encoding /WinAnsiEncoding >>")
	}
	for i := range pages {
		data := r.pdfPage(i+1, pages, r.Rows[i*perPage:min(len(r.Rows), (i+1)*perPage)])
		object(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 842 595] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", 6+i*2))
		object(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(data), data))
	}
	start := file.Len()
	fmt.Fprintf(&file, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&file, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&file, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), start)
	return file.Bytes()
}
