package sanidad

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func validateLimitOffset(limit, offset int) (int, int, error) {
	if limit < 0 {
		return 0, 0, &ValidationError{Message: "limit must be >= 0"}
	}
	if limit > MaxLimit {
		return 0, 0, &ValidationError{Message: fmt.Sprintf("limit must be <= %d", MaxLimit)}
	}
	if offset < 0 {
		return 0, 0, &ValidationError{Message: "offset must be >= 0"}
	}
	if offset > MaxOffset {
		return 0, 0, &ValidationError{Message: fmt.Sprintf("offset must be <= %d", MaxOffset)}
	}
	return limit, offset, nil
}

func validateOptionalFilter(name, raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	return ValidateFilterText(name, raw)
}

func matchesCodeOrName(filter, code, name string) bool {
	if filter == "" {
		return true
	}
	if _, err := ParseStrictBase10Int(filter); err == nil {
		return normalizeTwoDigitCode(filter) == normalizeTwoDigitCode(code) || strings.TrimLeft(filter, "0") == strings.TrimLeft(code, "0")
	}
	nf := FoldSearch(filter)
	if strings.EqualFold(strings.TrimSpace(filter), strings.TrimSpace(code)) {
		return true
	}
	return strings.Contains(FoldSearch(name), nf)
}

func matchesExactCodeOrName(filter, code, name string) bool {
	if filter == "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(filter), strings.TrimSpace(code)) {
		return true
	}
	return strings.Contains(FoldSearch(name), FoldSearch(filter))
}

func matchesAnyFolded(query string, fields ...string) bool {
	if query == "" {
		return true
	}
	nq := FoldSearch(query)
	for _, f := range fields {
		if f != "" && strings.Contains(FoldSearch(f), nq) {
			return true
		}
	}
	return false
}

func paginateSlice[T any](items []T, limit, offset int) []T {
	if offset >= len(items) {
		return []T{}
	}
	end := len(items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	out := make([]T, end-offset)
	copy(out, items[offset:end])
	return out
}

// ListDatasets returns local catalog metadata for the official Ministry of Health ZIP snapshots.
// Performs zero network requests and zero disk writes.
func (c *Client) ListDatasets() *DatasetsResult {
	base := DefaultBaseURL
	loopback := false
	if c != nil {
		base = c.baseURL
		loopback = c.loopbackOnly
	}
	datasets := []DatasetInfo{
		{
			ID:           "cnh_2024",
			Name:         "National Hospital Catalog (Catálogo Nacional de Hospitales)",
			SnapshotYear: SnapshotYearCNH,
			URL:          base + PathCNH2024,
			Encoding:     "ISO-8859-1",
			Format:       "ZIP + TSV (headed)",
			Members:      []string{"DIRECTORIO DE CENTROS.txt", "ESTRUCTURA FUNCIONAL.txt"},
			Description:  "Official directory of hospitals in Spain with bed counts, center class, functional dependency, complex membership, and high-technology equipment.",
		},
		{
			ID:           "cnh_metadata_2024",
			Name:         "National Hospital Catalog Lookup Metadata",
			SnapshotYear: SnapshotYearCNH,
			URL:          base + PathCNHMetadata2024,
			Encoding:     "ISO-8859-1",
			Format:       "ZIP + TSV (headed)",
			Members:      []string{"CCAA.txt", "PROVINCIAS.txt", "MUNICIPIOS.txt", "CLASE DE CENTRO.txt", "ALTAS DE HOSPITALES.txt", "BAJAS DE CENTROS.txt"},
			Description:  "Reference lookup tables and annual hospital additions/removals accompanying CNH 2024.",
		},
		{
			ID:           "siap_ap_2026",
			Name:         "Primary Care Centers Catalog (Catálogo de Centros de Atención Primaria - SIAP)",
			SnapshotYear: SnapshotYearAP,
			URL:          base + PathAP2026,
			Encoding:     "ISO-8859-1",
			Format:       "ZIP + semicolon-delimited CSV (headerless)",
			Members:      []string{"SIAP_CENTROS.txt", "SIAP_ZONABASICA.txt", "SIAP_AREASALUD_CD.txt", "CH_MUNICIPIOS.txt", "SIAP_PROVINCIAS.txt", "SIAP_CCAA.txt", "SIAP_TIPOCENTRO.txt", "SIAP_MOD_GESTIONES.txt", "SIAP_ACRED_DOCEN.txt"},
			Description:  "Official catalog of primary care health centers, local clinics, basic health zones, health areas, and teaching accreditations.",
		},
		{
			ID:           "due_2025",
			Name:         "Emergency Care Devices Catalog (Catálogo de Dispositivos de Urgencias Extrahospitalarias)",
			SnapshotYear: SnapshotYearDUE,
			URL:          base + PathDUE2025,
			Encoding:     "ISO-8859-1",
			Format:       "ZIP + semicolon-delimited CSV (headerless)",
			Members:      []string{"SIAP_DISP_EXTRAS.txt", "CH_MUNICIPIOS.txt", "SIAP_PROVINCIAS.txt", "SIAP_CCAA.txt"},
			Description:  "Official catalog of out-of-hospital emergency care devices (PAC, SUAP, CAC, SAR, CUAP, etc.) with opening schedules.",
		},
	}
	return &DatasetsResult{
		Source:           SourceAttribution,
		LegalNotice:      LegalNotice,
		LoopbackOverride: loopback,
		Count:            len(datasets),
		Datasets:         datasets,
	}
}

// SearchHospitals queries CNH 2024 hospitals with pre-I/O filter validation.
func (c *Client) SearchHospitals(ctx context.Context, f HospitalSearchFilter) (*HospitalsResult, error) {
	ccaa, err := validateOptionalFilter("ccaa", f.CCAA)
	if err != nil {
		return nil, err
	}
	province, err := validateOptionalFilter("province", f.Province)
	if err != nil {
		return nil, err
	}
	municipality, err := validateOptionalFilter("municipality", f.Municipality)
	if err != nil {
		return nil, err
	}
	class, err := validateOptionalFilter("class", f.Class)
	if err != nil {
		return nil, err
	}
	dep, err := validateOptionalFilter("dependency", f.Dependency)
	if err != nil {
		return nil, err
	}
	query, err := validateOptionalFilter("query", f.Query)
	if err != nil {
		return nil, err
	}
	if f.MinBeds != nil && *f.MinBeds < 0 {
		return nil, &ValidationError{Message: "min-beds must be >= 0"}
	}
	limit, offset, err := validateLimitOffset(f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}

	var parsed *parsedCNH
	fetchedAt, cached, err := c.fetchZipSnapshot(ctx, PathCNH2024, "CNH_2024", func(zipBytes []byte) error {
		p, perr := parseCNH2024Zip(zipBytes)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	})
	if err != nil {
		return nil, err
	}

	warnings := append([]string(nil), parsed.warnings...)
	matched := make([]Hospital, 0, len(parsed.hospitals))
	excludedMissingBeds := 0

	for _, h := range parsed.hospitals {
		if !matchesCodeOrName(ccaa, h.CCAACode, h.CCAA) {
			continue
		}
		if !matchesCodeOrName(province, h.ProvinceCode, h.Province) {
			continue
		}
		if municipality != "" && !matchesExactCodeOrName(municipality, h.MunicipalityCode, h.Municipality) {
			continue
		}
		if !matchesExactCodeOrName(class, h.ClassCode, h.Class) {
			continue
		}
		if !matchesExactCodeOrName(dep, h.DependencyCode, h.Dependency) {
			continue
		}
		if !matchesAnyFolded(query, h.Name, h.ComplexName, h.Municipality, h.Province, h.Address, h.CODCNH, h.CCN) {
			continue
		}
		if f.MinBeds != nil {
			if h.Beds == nil {
				excludedMissingBeds++
				continue
			}
			if *h.Beds < *f.MinBeds {
				continue
			}
		}
		// Keep list results concise: omit per-hospital equipment detail (returned by hospital <codcnh>).
		item := h
		item.FunctionalStructure = nil
		matched = append(matched, item)
	}

	if excludedMissingBeds > 0 {
		warnings = append(warnings, fmt.Sprintf("excluded %d hospital(s) with missing or unparseable bed counts when applying min-beds filter", excludedMissingBeds))
	}

	page := paginateSlice(matched, limit, offset)
	return &HospitalsResult{
		Dataset:          "CNH_2024",
		SnapshotYear:     SnapshotYearCNH,
		Source:           SourceAttribution,
		SourceURL:        c.baseURL + PathCNH2024,
		LegalNotice:      LegalNotice,
		LoopbackOverride: c.loopbackOnly,
		FetchedAt:        fetchedAt.UTC().Format(time.RFC3339),
		Cached:           cached,
		TotalInDataset:   len(parsed.hospitals),
		TotalMatching:    len(matched),
		Count:            len(page),
		Limit:            limit,
		Offset:           offset,
		Warnings:         warnings,
		Hospitals:        page,
	}, nil
}

// GetHospital returns detailed information for a single hospital by CODCNH,
// enriched with ESTRUCTURA FUNCIONAL.txt when present in CNH_2024.zip.
func (c *Client) GetHospital(ctx context.Context, rawCODCNH string) (*HospitalDetailResult, error) {
	codcnh, err := ValidateCODCNH(rawCODCNH)
	if err != nil {
		return nil, err
	}

	var parsed *parsedCNH
	fetchedAt, cached, err := c.fetchZipSnapshot(ctx, PathCNH2024, "CNH_2024", func(zipBytes []byte) error {
		p, perr := parseCNH2024Zip(zipBytes)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	})
	if err != nil {
		return nil, err
	}

	idx, ok := parsed.byCODCNH[codcnh]
	if !ok {
		return nil, &NotFoundError{Message: fmt.Sprintf("hospital with CODCNH %q not found in CNH 2024", codcnh)}
	}

	return &HospitalDetailResult{
		Dataset:          "CNH_2024",
		SnapshotYear:     SnapshotYearCNH,
		Source:           SourceAttribution,
		SourceURL:        c.baseURL + PathCNH2024,
		LegalNotice:      LegalNotice,
		LoopbackOverride: c.loopbackOnly,
		FetchedAt:        fetchedAt.UTC().Format(time.RFC3339),
		Cached:           cached,
		Warnings:         append([]string(nil), parsed.warnings...),
		Hospital:         parsed.hospitals[idx],
	}, nil
}

func checkSIAPMelillaNote(ccaa string) []string {
	if ccaa == "" {
		return nil
	}
	if n, err := ParseStrictBase10Int(ccaa); err == nil && n == 19 {
		return []string{"SIAP catalogs group Ceuta and Melilla under CCAA code 18 (CEUTA y MELILLA (INGESA)); filter by --province 51 (Ceuta) or --province 52 (Melilla) to separate them."}
	}
	return nil
}

// SearchPrimaryCare queries SIAP Primary Care Centers 2026.
func (c *Client) SearchPrimaryCare(ctx context.Context, f PrimaryCareFilter) (*PrimaryCareResult, error) {
	ccaa, err := validateOptionalFilter("ccaa", f.CCAA)
	if err != nil {
		return nil, err
	}
	province, err := validateOptionalFilter("province", f.Province)
	if err != nil {
		return nil, err
	}
	municipality, err := validateOptionalFilter("municipality", f.Municipality)
	if err != nil {
		return nil, err
	}
	area, err := validateOptionalFilter("area", f.Area)
	if err != nil {
		return nil, err
	}
	zone, err := validateOptionalFilter("zone", f.Zone)
	if err != nil {
		return nil, err
	}
	centerType, err := validateOptionalFilter("type", f.Type)
	if err != nil {
		return nil, err
	}
	query, err := validateOptionalFilter("query", f.Query)
	if err != nil {
		return nil, err
	}
	limit, offset, err := validateLimitOffset(f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}

	var parsed *parsedAP
	fetchedAt, cached, err := c.fetchZipSnapshot(ctx, PathAP2026, "SIAP_AP_2026", func(zipBytes []byte) error {
		p, perr := parseAP2026Zip(zipBytes)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	})
	if err != nil {
		return nil, err
	}

	warnings := append([]string(nil), parsed.warnings...)
	matched := make([]PrimaryCareCenter, 0, 64)
	excludedUnknownTeaching := 0

	for _, center := range parsed.centers {
		if !matchesCodeOrName(ccaa, center.CCAACode, center.CCAA) {
			continue
		}
		if !matchesCodeOrName(province, center.ProvinceCode, center.Province) {
			continue
		}
		if municipality != "" &&
			!matchesExactCodeOrName(municipality, center.MunicipalityCode, center.Municipality) &&
			!strings.Contains(FoldSearch(center.Locality), FoldSearch(municipality)) {
			continue
		}
		if !matchesExactCodeOrName(area, center.HealthAreaCode, center.HealthArea) {
			continue
		}
		if !matchesExactCodeOrName(zone, center.BasicHealthZoneCode, center.BasicHealthZone) {
			continue
		}
		if !matchesExactCodeOrName(centerType, center.CenterTypeCode, center.CenterType) {
			continue
		}
		if f.Teaching != nil {
			if center.TeachingAccredited == nil {
				excludedUnknownTeaching++
				continue
			}
			if *center.TeachingAccredited != *f.Teaching {
				continue
			}
		}
		if !matchesAnyFolded(query, center.Name, center.Locality, center.Municipality, center.Address, center.BasicHealthZone, center.HealthArea, center.CCN, center.CenterID) {
			continue
		}
		matched = append(matched, center)
	}

	if excludedUnknownTeaching > 0 {
		warnings = append(warnings, fmt.Sprintf("excluded %d primary care center(s) with missing teaching accreditation flag", excludedUnknownTeaching))
	}

	page := paginateSlice(matched, limit, offset)
	return &PrimaryCareResult{
		Dataset:          "SIAP_AP_2026",
		SnapshotYear:     SnapshotYearAP,
		Source:           SourceAttribution,
		SourceURL:        c.baseURL + PathAP2026,
		LegalNotice:      LegalNotice,
		LoopbackOverride: c.loopbackOnly,
		FetchedAt:        fetchedAt.UTC().Format(time.RFC3339),
		Cached:           cached,
		TotalInDataset:   len(parsed.centers),
		TotalMatching:    len(matched),
		Count:            len(page),
		Limit:            limit,
		Offset:           offset,
		Warnings:         warnings,
		Notes:            checkSIAPMelillaNote(ccaa),
		Centers:          page,
	}, nil
}

// ListHealthZones queries SIAP Basic Health Zones 2026.
func (c *Client) ListHealthZones(ctx context.Context, f HealthZonesFilter) (*HealthZonesResult, error) {
	ccaa, err := validateOptionalFilter("ccaa", f.CCAA)
	if err != nil {
		return nil, err
	}
	province, err := validateOptionalFilter("province", f.Province)
	if err != nil {
		return nil, err
	}
	area, err := validateOptionalFilter("area", f.Area)
	if err != nil {
		return nil, err
	}
	query, err := validateOptionalFilter("query", f.Query)
	if err != nil {
		return nil, err
	}
	limit, offset, err := validateLimitOffset(f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}

	var parsed *parsedAP
	fetchedAt, cached, err := c.fetchZipSnapshot(ctx, PathAP2026, "SIAP_AP_2026", func(zipBytes []byte) error {
		p, perr := parseAP2026Zip(zipBytes)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	})
	if err != nil {
		return nil, err
	}

	matched := make([]HealthZone, 0, 64)
	for _, z := range parsed.zones {
		if !matchesCodeOrName(ccaa, z.CCAACode, z.CCAA) {
			continue
		}
		if !matchesCodeOrName(province, z.ProvinceCode, z.Province) {
			continue
		}
		if !matchesExactCodeOrName(area, z.HealthAreaCode, z.HealthArea) {
			continue
		}
		if !matchesAnyFolded(query, z.ZoneName, z.ZoneCode, z.HealthArea, z.Province, z.CCAA) {
			continue
		}
		matched = append(matched, z)
	}

	page := paginateSlice(matched, limit, offset)
	return &HealthZonesResult{
		Dataset:          "SIAP_AP_2026",
		SnapshotYear:     SnapshotYearAP,
		Source:           SourceAttribution,
		SourceURL:        c.baseURL + PathAP2026,
		LegalNotice:      LegalNotice,
		LoopbackOverride: c.loopbackOnly,
		FetchedAt:        fetchedAt.UTC().Format(time.RFC3339),
		Cached:           cached,
		TotalInDataset:   len(parsed.zones),
		TotalMatching:    len(matched),
		Count:            len(page),
		Limit:            limit,
		Offset:           offset,
		Warnings:         append([]string(nil), parsed.warnings...),
		Notes:            checkSIAPMelillaNote(ccaa),
		Zones:            page,
	}, nil
}

// SearchEmergencyCare queries DUE 2025 out-of-hospital emergency care devices.
func (c *Client) SearchEmergencyCare(ctx context.Context, f EmergencyDevicesFilter) (*EmergencyDevicesResult, error) {
	ccaa, err := validateOptionalFilter("ccaa", f.CCAA)
	if err != nil {
		return nil, err
	}
	province, err := validateOptionalFilter("province", f.Province)
	if err != nil {
		return nil, err
	}
	municipality, err := validateOptionalFilter("municipality", f.Municipality)
	if err != nil {
		return nil, err
	}
	devType, err := validateOptionalFilter("type", f.Type)
	if err != nil {
		return nil, err
	}
	query, err := validateOptionalFilter("query", f.Query)
	if err != nil {
		return nil, err
	}
	limit, offset, err := validateLimitOffset(f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}

	var parsed *parsedDUE
	fetchedAt, cached, err := c.fetchZipSnapshot(ctx, PathDUE2025, "DUE_2025", func(zipBytes []byte) error {
		p, perr := parseDUE2025Zip(zipBytes)
		if perr != nil {
			return perr
		}
		parsed = p
		return nil
	})
	if err != nil {
		return nil, err
	}

	matched := make([]EmergencyDevice, 0, 64)
	for _, d := range parsed.devices {
		if !matchesCodeOrName(ccaa, d.CCAACode, d.CCAA) {
			continue
		}
		if !matchesCodeOrName(province, d.ProvinceCode, d.Province) {
			continue
		}
		if municipality != "" &&
			!matchesExactCodeOrName(municipality, d.MunicipalityCode, d.Municipality) &&
			!strings.Contains(FoldSearch(d.Locality), FoldSearch(municipality)) {
			continue
		}
		if devType != "" &&
			!matchesExactCodeOrName(devType, d.DeviceTypeShort, d.DeviceType) &&
			!strings.Contains(FoldSearch(d.DeviceCategory), FoldSearch(devType)) {
			continue
		}
		if !matchesAnyFolded(query, d.Name, d.Locality, d.Municipality, d.Address, d.Schedule, d.DeviceType, d.DeviceTypeShort, d.DeviceID) {
			continue
		}
		matched = append(matched, d)
	}

	page := paginateSlice(matched, limit, offset)
	return &EmergencyDevicesResult{
		Dataset:          "DUE_2025",
		SnapshotYear:     SnapshotYearDUE,
		Source:           SourceAttribution,
		SourceURL:        c.baseURL + PathDUE2025,
		LegalNotice:      LegalNotice,
		LoopbackOverride: c.loopbackOnly,
		FetchedAt:        fetchedAt.UTC().Format(time.RFC3339),
		Cached:           cached,
		TotalInDataset:   len(parsed.devices),
		TotalMatching:    len(matched),
		Count:            len(page),
		Limit:            limit,
		Offset:           offset,
		Warnings:         append([]string(nil), parsed.warnings...),
		Notes:            checkSIAPMelillaNote(ccaa),
		Devices:          page,
	}, nil
}
