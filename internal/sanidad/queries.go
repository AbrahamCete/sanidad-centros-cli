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
			ID:            "cnh_metadata_2024",
			Name:          "National Hospital Catalog Lookup Metadata",
			SnapshotYear:  SnapshotYearCNH,
			URL:           base + PathCNHMetadata2024,
			Encoding:      "ISO-8859-1",
			Format:        "ZIP + TSV (headed)",
			Members:       []string{"CCAA.txt", "PROVINCIAS.txt", "MUNICIPIOS.txt", "CLASE DE CENTRO.txt", "ALTAS DE HOSPITALES.txt", "BAJAS DE CENTROS.txt"},
			Description:   "Reference documentation accompanying CNH 2024: lookup tables and annual hospital additions/removals. Listed for completeness; it is not queried by any command.",
			ReferenceOnly: true,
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
	place, err := newPlaceFilter(f.CCAA, f.Province, f.Municipality, false)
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

	catalog := make([]municipalityLabel, 0, len(parsed.hospitals))
	for _, h := range parsed.hospitals {
		catalog = append(catalog, municipalityLabel{ine: h.MunicipalityINECode, name: h.Municipality})
	}
	// CNH lists only municipalities with a hospital, so an absent one is not an error.
	if err := place.resolveMunicipality(catalog, false, nil); err != nil {
		return nil, err
	}

	for _, h := range parsed.hospitals {
		if !place.matches(h.CCAACode, h.ProvinceCode, h.MunicipalityINECode, "") {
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

	placeWarnings, notes := place.report()
	warnings = append(warnings, placeWarnings...)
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
		Notes:            notes,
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

	hospital := parsed.hospitals[idx]
	warnings := append([]string(nil), parsed.warnings...)
	if parsed.unmatchedStructure[hospital.ComplexCode] {
		warnings = append(warnings, fmt.Sprintf("unmatched_functional_structure_rows: %d row(s) of ESTRUCTURA FUNCIONAL.txt describe a hospital complex instead of one hospital and are not shown; one of them holds the structure and equipment of complex %s (%s), which includes this hospital", len(parsed.unmatchedStructure), hospital.ComplexCode, hospital.ComplexName))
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
		Warnings:         warnings,
		Hospital:         hospital,
	}, nil
}

// SearchPrimaryCare queries SIAP Primary Care Centers 2026.
func (c *Client) SearchPrimaryCare(ctx context.Context, f PrimaryCareFilter) (*PrimaryCareResult, error) {
	place, err := newPlaceFilter(f.CCAA, f.Province, f.Municipality, true)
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

	localities := make([]string, 0, len(parsed.centers))
	for _, center := range parsed.centers {
		localities = append(localities, center.Locality)
	}
	if err := place.resolveMunicipality(parsed.munis, true, localities); err != nil {
		return nil, err
	}

	for _, center := range parsed.centers {
		if !place.matches(center.CCAACode, center.ProvinceCode, center.MunicipalityINECode, center.Locality) {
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

	placeWarnings, notes := place.report()
	warnings = append(warnings, placeWarnings...)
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
		Notes:            notes,
		Centers:          page,
	}, nil
}

// ListHealthZones queries SIAP Basic Health Zones 2026.
func (c *Client) ListHealthZones(ctx context.Context, f HealthZonesFilter) (*HealthZonesResult, error) {
	place, err := newPlaceFilter(f.CCAA, f.Province, "", true)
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

	warnings := append([]string(nil), parsed.warnings...)
	matched := make([]HealthZone, 0, 64)
	for _, z := range parsed.zones {
		if !place.matches(z.CCAACode, z.ProvinceCode, "", "") {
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

	placeWarnings, notes := place.report()
	warnings = append(warnings, placeWarnings...)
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
		Warnings:         warnings,
		Notes:            notes,
		Zones:            page,
	}, nil
}

// SearchEmergencyCare queries DUE 2025 out-of-hospital emergency care devices.
func (c *Client) SearchEmergencyCare(ctx context.Context, f EmergencyDevicesFilter) (*EmergencyDevicesResult, error) {
	place, err := newPlaceFilter(f.CCAA, f.Province, f.Municipality, true)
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

	warnings := append([]string(nil), parsed.warnings...)
	matched := make([]EmergencyDevice, 0, 64)
	localities := make([]string, 0, len(parsed.devices))
	for _, d := range parsed.devices {
		localities = append(localities, d.Locality)
	}
	if err := place.resolveMunicipality(parsed.munis, true, localities); err != nil {
		return nil, err
	}

	for _, d := range parsed.devices {
		if !place.matches(d.CCAACode, d.ProvinceCode, d.MunicipalityINECode, d.Locality) {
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

	placeWarnings, notes := place.report()
	warnings = append(warnings, placeWarnings...)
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
		Warnings:         warnings,
		Notes:            notes,
		Devices:          page,
	}, nil
}
