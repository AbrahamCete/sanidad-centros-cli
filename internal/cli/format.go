package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/AbrahamCete/sanidad-centros-cli/internal/sanidad"
)

// sanitizeText removes ANSI escape sequences (CSI/OSC/ESC), ASCII/C1 control chars,
// Unicode BiDi overrides/isolates/marks, and Unicode line/paragraph separators.
func sanitizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == 0x1b {
			if i+1 < len(runes) {
				next := runes[i+1]
				if next == '[' {
					i += 2
					for i < len(runes) && (runes[i] < 0x40 || runes[i] > 0x7e) {
						i++
					}
					continue
				}
				if next == ']' {
					i += 2
					for i < len(runes) {
						if runes[i] == 0x07 {
							break
						}
						if runes[i] == 0x1b && i+1 < len(runes) && runes[i+1] == '\\' {
							i++
							break
						}
						i++
					}
					continue
				}
				i++
			}
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			if r == '\t' || r == '\n' || r == '\r' {
				b.WriteByte(' ')
			}
			continue
		}
		if r == 0x061c || r == 0x200e || r == 0x200f ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x2028 || r == 0x2029 {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// writeContext writes data to w while honoring ctx cancellation so a CLI command
// blocked on an unread stdout/stderr pipe terminates promptly on SIGTERM/SIGINT.
func writeContext(ctx context.Context, w io.Writer, data []byte) error {
	if ctx == nil || ctx.Done() == nil {
		_, err := w.Write(data)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() {
		_, err := w.Write(data)
		errCh <- err
	}()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func writeJSON(ctx context.Context, w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeContext(ctx, w, escapeJSONDisplayControls(buf.Bytes()))
}

func fallbackDash(s string) string {
	c := sanitizeText(strings.TrimSpace(s))
	if c == "" {
		return "-"
	}
	return c
}

func formatOptInt(v *int) string {
	if v == nil {
		return "-"
	}
	return strconv.Itoa(*v)
}

func formatOptBool(v *bool) string {
	if v == nil {
		return "-"
	}
	if *v {
		return "yes"
	}
	return "no"
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func writeSourceFooter(buf *bytes.Buffer, source, sourceURL string, loopback bool) {
	if loopback {
		fmt.Fprintln(buf, "Note: Using local loopback override (SANIDAD_CENTROS_BASE_URL).")
	}
	if sourceURL != "" {
		fmt.Fprintf(buf, "Source: %s — %s\n", sanitizeText(source), sanitizeText(sourceURL))
	} else {
		fmt.Fprintf(buf, "Source: %s\n", sanitizeText(source))
	}
}

func renderHospitalsHuman(ctx context.Context, w io.Writer, res *sanidad.HospitalsResult) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "National Hospital Catalog (CNH %d): showing %d of %d matching (dataset total: %d)\n",
		res.SnapshotYear, res.Count, res.TotalMatching, res.TotalInDataset)
	for _, note := range res.Notes {
		fmt.Fprintf(&buf, "Note: %s\n", sanitizeText(note))
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(&buf, "Warning: %s\n", sanitizeText(warn))
	}
	if len(res.Hospitals) == 0 {
		fmt.Fprintln(&buf, "No hospitals match the current filter.")
		writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
		return writeContext(ctx, w, buf.Bytes())
	}
	fmt.Fprintf(&buf, "%-8s  %-5s  %-5s  %-22s  %-16s  %s\n", "CODCNH", "BEDS", "CLASS", "MUNICIPALITY", "PROVINCE", "NAME")
	for _, h := range res.Hospitals {
		fmt.Fprintf(&buf, "%-8s  %-5s  %-5s  %-22s  %-16s  %s\n",
			truncate(fallbackDash(h.CODCNH), 8),
			truncate(formatOptInt(h.Beds), 5),
			truncate(fallbackDash(h.ClassCode), 5),
			truncate(fallbackDash(h.Municipality), 22),
			truncate(fallbackDash(h.Province), 16),
			fallbackDash(h.Name),
		)
	}
	writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
	return writeContext(ctx, w, buf.Bytes())
}

func renderHospitalDetailHuman(ctx context.Context, w io.Writer, res *sanidad.HospitalDetailResult) error {
	var buf bytes.Buffer
	h := res.Hospital
	fmt.Fprintf(&buf, "Hospital %s (%s) — CNH %d\n", fallbackDash(h.Name), fallbackDash(h.CODCNH), res.SnapshotYear)
	fmt.Fprintf(&buf, "CCN: %s\n", fallbackDash(h.CCN))
	fmt.Fprintf(&buf, "Class: %s (%s)\n", fallbackDash(h.Class), fallbackDash(h.ClassCode))
	fmt.Fprintf(&buf, "Dependency: %s (%s)\n", fallbackDash(h.Dependency), fallbackDash(h.DependencyCode))
	fmt.Fprintf(&buf, "Beds: %s\n", formatOptInt(h.Beds))
	fmt.Fprintf(&buf, "Address: %s, %s %s (%s, %s)\n",
		fallbackDash(h.Address), fallbackDash(h.PostalCode), fallbackDash(h.Municipality), fallbackDash(h.Province), fallbackDash(h.CCAA))
	fmt.Fprintf(&buf, "Phone: %s | Email: %s\n", fallbackDash(h.Phone), fallbackDash(h.Email))
	fmt.Fprintf(&buf, "Complex: %s", formatOptBool(h.PartOfComplex))
	if h.ComplexName != "" {
		fmt.Fprintf(&buf, " (%s, %s)", fallbackDash(h.ComplexName), fallbackDash(h.ComplexCode))
	}
	fmt.Fprintln(&buf)
	if fs := h.FunctionalStructure; fs != nil {
		fmt.Fprintf(&buf, "Teaching accredited: %s | Agreement: %s\n", formatOptBool(fs.TeachingAccredited), fallbackDash(fs.AgreementType))
		if fs.ComplexAggregated {
			fmt.Fprintln(&buf, "Functional structure note: Some or all equipment metrics are aggregated at hospital complex level (DC) in upstream data.")
		}
		if eq := fs.Equipment; eq != nil {
			fmt.Fprintf(&buf, "Equipment: TAC=%s RMN=%s GAM=%s HEM=%s ASD=%s LIT=%s BCO=%s ALI=%s SPECT=%s PET=%s MAMO=%s DO=%s DIAL=%s\n",
				formatOptInt(eq.TAC), formatOptInt(eq.RMN), formatOptInt(eq.GammaCamera), formatOptInt(eq.Hemodynamics),
				formatOptInt(eq.DigitalAngio), formatOptInt(eq.Lithotripsy), formatOptInt(eq.CobaltBomb), formatOptInt(eq.LinearAccelerator),
				formatOptInt(eq.SPECT), formatOptInt(eq.PET), formatOptInt(eq.Mammography), formatOptInt(eq.BoneDensitometry), formatOptInt(eq.Dialysis))
		}
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(&buf, "Warning: %s\n", sanitizeText(warn))
	}
	writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
	return writeContext(ctx, w, buf.Bytes())
}

func renderPrimaryCareHuman(ctx context.Context, w io.Writer, res *sanidad.PrimaryCareResult) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Primary Care Centers (SIAP AP %d): showing %d of %d matching (dataset total: %d)\n",
		res.SnapshotYear, res.Count, res.TotalMatching, res.TotalInDataset)
	for _, note := range res.Notes {
		fmt.Fprintf(&buf, "Note: %s\n", sanitizeText(note))
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(&buf, "Warning: %s\n", sanitizeText(warn))
	}
	if len(res.Centers) == 0 {
		fmt.Fprintln(&buf, "No primary care centers match the current filter.")
		writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
		return writeContext(ctx, w, buf.Bytes())
	}
	fmt.Fprintf(&buf, "%-8s  %-17s  %-20s  %-14s  %s\n", "ID", "TYPE", "MUNICIPALITY", "PROVINCE", "NAME")
	for _, c := range res.Centers {
		fmt.Fprintf(&buf, "%-8s  %-17s  %-20s  %-14s  %s\n",
			truncate(fallbackDash(c.CenterID), 8),
			truncate(fallbackDash(c.CenterType), 17),
			truncate(fallbackDash(c.Municipality), 20),
			truncate(fallbackDash(c.Province), 14),
			fallbackDash(c.Name),
		)
	}
	writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
	return writeContext(ctx, w, buf.Bytes())
}

func renderHealthZonesHuman(ctx context.Context, w io.Writer, res *sanidad.HealthZonesResult) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Basic Health Zones (SIAP AP %d): showing %d of %d matching (dataset total: %d)\n",
		res.SnapshotYear, res.Count, res.TotalMatching, res.TotalInDataset)
	for _, note := range res.Notes {
		fmt.Fprintf(&buf, "Note: %s\n", sanitizeText(note))
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(&buf, "Warning: %s\n", sanitizeText(warn))
	}
	if len(res.Zones) == 0 {
		fmt.Fprintln(&buf, "No basic health zones match the current filter.")
		writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
		return writeContext(ctx, w, buf.Bytes())
	}
	fmt.Fprintf(&buf, "%-7s  %-7s  %-24s  %-16s  %s\n", "CODE", "CENTERS", "HEALTH AREA", "PROVINCE", "ZONE NAME")
	for _, z := range res.Zones {
		fmt.Fprintf(&buf, "%-7s  %-7s  %-24s  %-16s  %s\n",
			truncate(fallbackDash(z.ZoneCode), 7),
			truncate(formatOptInt(z.CenterCount), 7),
			truncate(fallbackDash(z.HealthArea), 24),
			truncate(fallbackDash(z.Province), 16),
			fallbackDash(z.ZoneName),
		)
	}
	writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
	return writeContext(ctx, w, buf.Bytes())
}

func renderEmergencyHuman(ctx context.Context, w io.Writer, res *sanidad.EmergencyDevicesResult) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Emergency Care Devices (DUE %d): showing %d of %d matching (dataset total: %d)\n",
		res.SnapshotYear, res.Count, res.TotalMatching, res.TotalInDataset)
	for _, note := range res.Notes {
		fmt.Fprintf(&buf, "Note: %s\n", sanitizeText(note))
	}
	for _, warn := range res.Warnings {
		fmt.Fprintf(&buf, "Warning: %s\n", sanitizeText(warn))
	}
	if len(res.Devices) == 0 {
		fmt.Fprintln(&buf, "No emergency care devices match the current filter.")
		writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
		return writeContext(ctx, w, buf.Bytes())
	}
	fmt.Fprintf(&buf, "%-6s  %-10s  %-18s  %-14s  %s\n", "ID", "TYPE", "MUNICIPALITY", "PROVINCE", "NAME")
	for _, d := range res.Devices {
		fmt.Fprintf(&buf, "%-6s  %-10s  %-18s  %-14s  %s\n",
			truncate(fallbackDash(d.DeviceID), 6),
			truncate(fallbackDash(d.DeviceTypeShort), 10),
			truncate(fallbackDash(d.Municipality), 18),
			truncate(fallbackDash(d.Province), 14),
			fallbackDash(d.Name),
		)
	}
	writeSourceFooter(&buf, res.Source, res.SourceURL, res.LoopbackOverride)
	return writeContext(ctx, w, buf.Bytes())
}

func renderDatasetsHuman(ctx context.Context, w io.Writer, res *sanidad.DatasetsResult) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Official Ministry of Health Microdata Snapshots (%d datasets):\n", res.Count)
	fmt.Fprintf(&buf, "%-18s  %-4s  %-10s  %s\n", "ID", "YEAR", "ENCODING", "NAME")
	for _, d := range res.Datasets {
		fmt.Fprintf(&buf, "%-18s  %-4d  %-10s  %s\n",
			truncate(fallbackDash(d.ID), 18),
			d.SnapshotYear,
			truncate(fallbackDash(d.Encoding), 10),
			fallbackDash(d.Name),
		)
		fmt.Fprintf(&buf, "  URL: %s\n", sanitizeText(d.URL))
		if d.ReferenceOnly {
			fmt.Fprintln(&buf, "  Reference only: not queried by any command.")
		}
	}
	writeSourceFooter(&buf, res.Source, "", res.LoopbackOverride)
	return writeContext(ctx, w, buf.Bytes())
}
