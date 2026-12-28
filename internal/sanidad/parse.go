package sanidad

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	maxZipEntries           = 64
	maxZipEntryDecompressed = 16 << 20 // 16 MiB per member
	maxZipTotalDecompressed = 32 << 20 // 32 MiB total archive decompressed
)

// DecodeISO88591 converts ISO-8859-1 (Latin-1) bytes directly to UTF-8 without external dependencies.
// Each byte 0x00..0xFF maps 1:1 to Unicode code point U+0000..U+00FF.
func DecodeISO88591(raw []byte) string {
	var b strings.Builder
	b.Grow(len(raw) + len(raw)/8)
	for _, c := range raw {
		b.WriteRune(rune(c))
	}
	return b.String()
}

func validateZipMemberName(name string) error {
	if name == "" {
		return errors.New("ZIP archive contains an entry with an empty filename")
	}
	if !utf8.ValidString(name) {
		return errors.New("ZIP archive contains an entry with invalid UTF-8 filename")
	}
	if HasControlChars(name) {
		return errors.New("ZIP archive contains an entry with control characters in filename")
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return errors.New("ZIP archive contains an entry with unsafe path separator")
	}
	if len(name) >= 2 && name[1] == ':' {
		return errors.New("ZIP archive contains an entry with drive prefix")
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return errors.New("ZIP archive contains path traversal entry")
		}
	}
	cleaned := path.Clean(name)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return errors.New("ZIP archive contains path traversal entry")
	}
	return nil
}

// extractZipMembers validates archive structure against ZIP-bomb and path-traversal attacks,
// and extracts only the requested target member names (map[exactName]required).
func extractZipMembers(zipBytes []byte, targets map[string]bool) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return nil, &UpstreamError{Message: "upstream archive is not a valid ZIP file"}
	}
	if len(zr.File) == 0 {
		return nil, &UpstreamError{Message: "upstream ZIP archive is empty"}
	}
	if len(zr.File) > maxZipEntries {
		return nil, &UpstreamError{Message: fmt.Sprintf("upstream ZIP archive exceeds maximum of %d entries", maxZipEntries)}
	}

	seenExact := make(map[string]struct{}, len(zr.File))
	seenFold := make(map[string]string, len(zr.File))
	extracted := make(map[string][]byte, len(targets))
	var totalDecompressed int64
	var declaredTotal uint64

	for _, f := range zr.File {
		if err := validateZipMemberName(f.Name); err != nil {
			return nil, &UpstreamError{Message: err.Error()}
		}
		if _, dup := seenExact[f.Name]; dup {
			return nil, &UpstreamError{Message: fmt.Sprintf("upstream ZIP archive contains duplicate member %q", StripControlAndBiDi(f.Name))}
		}
		seenExact[f.Name] = struct{}{}

		folded := strings.ToLower(f.Name)
		if prev, dup := seenFold[folded]; dup {
			return nil, &UpstreamError{Message: fmt.Sprintf("upstream ZIP archive contains conflicting member names %q and %q", StripControlAndBiDi(prev), StripControlAndBiDi(f.Name))}
		}
		seenFold[folded] = f.Name

		if f.FileInfo().IsDir() {
			continue
		}
		// Enforce declared decompressed caps on ALL archive members, including non-targets.
		if f.UncompressedSize64 > maxZipEntryDecompressed {
			return nil, &UpstreamError{Message: fmt.Sprintf("ZIP member %q exceeds %d-byte decompressed limit", StripControlAndBiDi(f.Name), maxZipEntryDecompressed)}
		}
		declaredTotal += f.UncompressedSize64
		if declaredTotal > maxZipTotalDecompressed {
			return nil, &UpstreamError{Message: fmt.Sprintf("ZIP archive exceeds %d-byte total decompressed limit", maxZipTotalDecompressed)}
		}
		if _, want := targets[f.Name]; !want {
			continue
		}

		remaining := int64(maxZipTotalDecompressed) - totalDecompressed
		if remaining <= 0 {
			return nil, &UpstreamError{Message: fmt.Sprintf("ZIP archive exceeds %d-byte total decompressed limit", maxZipTotalDecompressed)}
		}
		entryLimit := int64(maxZipEntryDecompressed)
		if remaining < entryLimit {
			entryLimit = remaining
		}

		rc, err := f.Open()
		if err != nil {
			return nil, &UpstreamError{Message: fmt.Sprintf("failed to open ZIP member %q", StripControlAndBiDi(f.Name))}
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, entryLimit+1))
		closeErr := rc.Close()

		if readErr != nil {
			return nil, &UpstreamError{Message: fmt.Sprintf("failed to decompress ZIP member %q", StripControlAndBiDi(f.Name))}
		}
		if int64(len(data)) > entryLimit {
			if int64(len(data)) > maxZipEntryDecompressed {
				return nil, &UpstreamError{Message: fmt.Sprintf("ZIP member %q exceeded %d-byte decompressed cap", StripControlAndBiDi(f.Name), maxZipEntryDecompressed)}
			}
			return nil, &UpstreamError{Message: fmt.Sprintf("ZIP archive exceeded %d-byte total decompressed cap", maxZipTotalDecompressed)}
		}
		if closeErr != nil {
			return nil, &UpstreamError{Message: fmt.Sprintf("ZIP member %q failed integrity verification on close", StripControlAndBiDi(f.Name))}
		}

		totalDecompressed += int64(len(data))
		extracted[f.Name] = data
	}

	for name, required := range targets {
		if required {
			if _, ok := extracted[name]; !ok {
				return nil, &UpstreamError{Message: fmt.Sprintf("upstream ZIP archive is missing expected file %q", name)}
			}
		}
	}
	return extracted, nil
}

func readDelimitedLatin1(raw []byte, comma rune) ([][]string, error) {
	decoded := DecodeISO88591(raw)
	r := csv.NewReader(strings.NewReader(decoded))
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.ReuseRecord = false
	var rows [][]string
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, rec)
	}
	return rows, nil
}

func parseYesNo(raw string) (*bool, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "":
		return nil, true
	case "S":
		return boolPtr(true), true
	case "N":
		return boolPtr(false), true
	default:
		return nil, false
	}
}

func parseOptionalNonNegInt(raw string) (*int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, true
	}
	n, err := ParseStrictBase10Int(s)
	if err != nil {
		return nil, false
	}
	return intPtr(n), true
}

// --- CNH 2024 Parser ---

var expectedCNHDirectoryHeader = []string{
	"ccn",
	"codcnh",
	"nombre centro",
	"direccion",
	"telefono",
	"cod municipio",
	"municipio",
	"cod provincia",
	"provincia",
	"cod ccaa",
	"ccaa",
	"codigo postal",
	"camas",
	"cod clase de centro",
	"clase de centro",
	"cod dep funcional",
	"dependencia funcional",
	"forma parte complejo",
	"codidcom",
	"nombre del complejo",
	"alta",
	"email",
}

type parsedCNH struct {
	hospitals []Hospital
	byCODCNH  map[string]int
	warnings  []string
	// unmatchedStructure holds the codes of ESTRUCTURA FUNCIONAL.txt rows without a
	// hospital row: they describe whole hospital complexes.
	unmatchedStructure map[string]bool
}

func parseCNH2024Zip(zipBytes []byte) (*parsedCNH, error) {
	files, err := extractZipMembers(zipBytes, map[string]bool{
		"DIRECTORIO DE CENTROS.txt": true,
		"ESTRUCTURA FUNCIONAL.txt":  false,
	})
	if err != nil {
		return nil, err
	}

	rows, err := readDelimitedLatin1(files["DIRECTORIO DE CENTROS.txt"], '\t')
	if err != nil {
		return nil, &UpstreamError{Message: "failed to parse CNH DIRECTORIO DE CENTROS.txt as tab-delimited records"}
	}
	if len(rows) < 2 {
		return nil, &UpstreamError{Message: "CNH DIRECTORIO DE CENTROS.txt contains no hospital records"}
	}

	hdr := rows[0]
	if len(hdr) != len(expectedCNHDirectoryHeader) {
		return nil, &UpstreamError{Message: fmt.Sprintf("CNH DIRECTORIO DE CENTROS.txt header has %d columns, expected %d", len(hdr), len(expectedCNHDirectoryHeader))}
	}
	for i, want := range expectedCNHDirectoryHeader {
		if FoldSearch(hdr[i]) != want {
			return nil, &UpstreamError{Message: fmt.Sprintf("CNH DIRECTORIO DE CENTROS.txt column %d header mismatch (got %q)", i+1, StripControlAndBiDi(hdr[i]))}
		}
	}

	var (
		hospitals        = make([]Hospital, 0, len(rows)-1)
		byCODCNH         = make(map[string]int, len(rows)-1)
		warnings         []string
		skippedRows      int
		unparseableBeds  int
		unparseableFlags int
	)

	for _, rec := range rows[1:] {
		if len(rec) != len(expectedCNHDirectoryHeader) {
			skippedRows++
			continue
		}
		codcnh := strings.TrimSpace(rec[1])
		name := strings.TrimSpace(rec[2])
		if codcnh == "" || name == "" {
			skippedRows++
			continue
		}
		beds, okBeds := parseOptionalNonNegInt(rec[12])
		if !okBeds {
			unparseableBeds++
		}
		partComplex, okComplex := parseYesNo(rec[17])
		if !okComplex {
			unparseableFlags++
		}
		newThisYear, okAlta := parseYesNo(rec[20])
		if !okAlta {
			unparseableFlags++
		}

		h := Hospital{
			CCN:              strings.TrimSpace(rec[0]),
			CODCNH:           codcnh,
			Name:             name,
			Address:          strings.TrimSpace(rec[3]),
			Phone:            strings.TrimSpace(rec[4]),
			MunicipalityCode: padMunicipalityCode(rec[5]),
			Municipality:     strings.TrimSpace(rec[6]),
			ProvinceCode:     normalizeTwoDigitCode(rec[7]),
			Province:         strings.TrimSpace(rec[8]),
			CCAACode:         normalizeTwoDigitCode(rec[9]),
			CCAA:             strings.TrimSpace(rec[10]),
			PostalCode:       strings.TrimSpace(rec[11]),
			Beds:             beds,
			ClassCode:        strings.TrimSpace(rec[13]),
			Class:            strings.TrimSpace(rec[14]),
			DependencyCode:   strings.TrimSpace(rec[15]),
			Dependency:       strings.TrimSpace(rec[16]),
			PartOfComplex:    partComplex,
			ComplexCode:      strings.TrimSpace(rec[18]),
			ComplexName:      strings.TrimSpace(rec[19]),
			NewThisYear:      newThisYear,
			Email:            strings.TrimSpace(rec[21]),
		}
		h.MunicipalityINECode = ineMunicipalityCode(h.MunicipalityCode)
		byCODCNH[codcnh] = len(hospitals)
		hospitals = append(hospitals, h)
	}

	if len(hospitals) == 0 {
		return nil, &UpstreamError{Message: "all hospital rows in CNH DIRECTORIO DE CENTROS.txt were malformed or unusable"}
	}
	if skippedRows > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed hospital row(s) in DIRECTORIO DE CENTROS.txt", skippedRows))
	}
	if unparseableBeds > 0 {
		warnings = append(warnings, fmt.Sprintf("omitted unparseable bed count on %d hospital row(s)", unparseableBeds))
	}
	if unparseableFlags > 0 {
		warnings = append(warnings, fmt.Sprintf("omitted unrecognized boolean flag value on %d hospital field(s)", unparseableFlags))
	}

	unmatchedStructure := make(map[string]bool)
	if efRaw, ok := files["ESTRUCTURA FUNCIONAL.txt"]; ok {
		if efMap, efWarn, efErr := parseCNHFunctionalStructure(efRaw); efErr == nil {
			for cod, fs := range efMap {
				if idx, found := byCODCNH[cod]; found {
					hospitals[idx].FunctionalStructure = fs
				} else {
					unmatchedStructure[cod] = true
				}
			}
			warnings = append(warnings, efWarn...)
		} else {
			warnings = append(warnings, "optional ESTRUCTURA FUNCIONAL.txt could not be parsed: "+efErr.Error())
		}
	}

	return &parsedCNH{
		hospitals: hospitals,
		byCODCNH:  byCODCNH,
		warnings:  warnings,

		unmatchedStructure: unmatchedStructure,
	}, nil
}

var expectedCNHFunctionalStructureHeader = []string{
	"ccn",
	"codcnh",
	"nombre centro",
	"cod provincia",
	"provincia",
	"cod ccaa",
	"ccaa",
	"ad",
	"cod concierto",
	"concierto",
	"forma parte complejo",
	"codidcom",
	"nombre del complejo",
	"es comlejo",
	"alta",
	"tac",
	"rmn",
	"gam",
	"hem",
	"asd",
	"lit",
	"bco",
	"ali",
	"spect",
	"pet",
	"mamo",
	"do",
	"dial",
}

func parseCNHFunctionalStructure(raw []byte) (map[string]*HospitalFunctionalStructure, []string, error) {
	rows, err := readDelimitedLatin1(raw, '\t')
	if err != nil {
		return nil, nil, errors.New("invalid tab-delimited structure")
	}
	if len(rows) < 2 {
		return nil, nil, errors.New("no functional structure rows")
	}
	hdr := rows[0]
	if len(hdr) != len(expectedCNHFunctionalStructureHeader) {
		return nil, nil, fmt.Errorf("header has %d columns, expected %d", len(hdr), len(expectedCNHFunctionalStructureHeader))
	}
	for i, want := range expectedCNHFunctionalStructureHeader {
		if FoldSearch(hdr[i]) != want {
			return nil, nil, fmt.Errorf("column %d header mismatch (got %q)", i+1, StripControlAndBiDi(hdr[i]))
		}
	}

	out := make(map[string]*HospitalFunctionalStructure, len(rows)-1)
	var warnings []string
	skipped := 0
	for _, rec := range rows[1:] {
		if len(rec) != 28 {
			skipped++
			continue
		}
		cod := strings.TrimSpace(rec[1])
		if cod == "" {
			skipped++
			continue
		}

		fs := &HospitalFunctionalStructure{}
		adRaw := strings.ToUpper(strings.TrimSpace(rec[7]))
		if adRaw == "DC" {
			fs.ComplexAggregated = true
		} else if b, ok := parseYesNo(adRaw); ok {
			fs.TeachingAccredited = b
		}

		concCode := strings.TrimSpace(rec[8])
		concDesc := strings.TrimSpace(rec[9])
		if strings.EqualFold(concCode, "DC") || strings.EqualFold(concDesc, "DC") {
			fs.ComplexAggregated = true
		} else {
			fs.AgreementCode = concCode
			fs.AgreementType = concDesc
		}

		if b, ok := parseYesNo(rec[13]); ok {
			fs.IsComplex = b
		}

		eq := &HospitalEquipment{}
		hasEq := false
		parseEq := func(val string) *int {
			v := strings.TrimSpace(val)
			if v == "" {
				return nil
			}
			if strings.EqualFold(v, "DC") {
				fs.ComplexAggregated = true
				return nil
			}
			n, ok := parseOptionalNonNegInt(v)
			if ok && n != nil {
				hasEq = true
				return n
			}
			return nil
		}
		eq.TAC = parseEq(rec[15])
		eq.RMN = parseEq(rec[16])
		eq.GammaCamera = parseEq(rec[17])
		eq.Hemodynamics = parseEq(rec[18])
		eq.DigitalAngio = parseEq(rec[19])
		eq.Lithotripsy = parseEq(rec[20])
		eq.CobaltBomb = parseEq(rec[21])
		eq.LinearAccelerator = parseEq(rec[22])
		eq.SPECT = parseEq(rec[23])
		eq.PET = parseEq(rec[24])
		eq.Mammography = parseEq(rec[25])
		eq.BoneDensitometry = parseEq(rec[26])
		eq.Dialysis = parseEq(rec[27])
		if hasEq {
			fs.Equipment = eq
		}

		out[cod] = fs
	}
	if skipped > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in ESTRUCTURA FUNCIONAL.txt", skipped))
	}
	return out, warnings, nil
}

// --- Shared SIAP Geography Lookups ---

type siapGeoLookups struct {
	ccaaByCode map[string]string       // canonical 2-digit code -> name
	provByCode map[string]siapProvince // canonical 2-digit code -> info
	muniByCode map[string]siapMuni     // padded 6-digit code -> info
}

type siapProvince struct {
	code     string
	name     string
	ccaaCode string
}

type siapMuni struct {
	code     string
	provCode string
	name     string
}

func parseSIAPGeoLookups(files map[string][]byte) (*siapGeoLookups, []string, error) {
	geo := &siapGeoLookups{
		ccaaByCode: make(map[string]string),
		provByCode: make(map[string]siapProvince),
		muniByCode: make(map[string]siapMuni),
	}
	var warnings []string

	ccaaRows, err := readDelimitedLatin1(files["SIAP_CCAA.txt"], ';')
	if err != nil {
		return nil, nil, &UpstreamError{Message: "failed to parse SIAP_CCAA.txt"}
	}
	badCCAA := 0
	for _, r := range ccaaRows {
		if len(r) != 2 || strings.TrimSpace(r[0]) == "" {
			badCCAA++
			continue
		}
		code := normalizeTwoDigitCode(r[0])
		geo.ccaaByCode[code] = strings.TrimSpace(r[1])
	}
	if len(geo.ccaaByCode) == 0 {
		return nil, nil, &UpstreamError{Message: "SIAP_CCAA.txt contains no valid CCAA lookup rows"}
	}
	if badCCAA > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in SIAP_CCAA.txt", badCCAA))
	}

	provRows, err := readDelimitedLatin1(files["SIAP_PROVINCIAS.txt"], ';')
	if err != nil {
		return nil, nil, &UpstreamError{Message: "failed to parse SIAP_PROVINCIAS.txt"}
	}
	badProv := 0
	for _, r := range provRows {
		if len(r) != 3 || strings.TrimSpace(r[0]) == "" {
			badProv++
			continue
		}
		pCode := normalizeTwoDigitCode(r[0])
		cCode := normalizeTwoDigitCode(r[2])
		geo.provByCode[pCode] = siapProvince{
			code:     pCode,
			name:     strings.TrimSpace(r[1]),
			ccaaCode: cCode,
		}
	}
	if len(geo.provByCode) == 0 {
		return nil, nil, &UpstreamError{Message: "SIAP_PROVINCIAS.txt contains no valid province lookup rows"}
	}
	if badProv > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in SIAP_PROVINCIAS.txt", badProv))
	}

	muniRows, err := readDelimitedLatin1(files["CH_MUNICIPIOS.txt"], ';')
	if err != nil {
		return nil, nil, &UpstreamError{Message: "failed to parse CH_MUNICIPIOS.txt"}
	}
	badMuni := 0
	for _, r := range muniRows {
		if len(r) != 3 || strings.TrimSpace(r[0]) == "" {
			badMuni++
			continue
		}
		code := padMunicipalityCode(r[0])
		geo.muniByCode[code] = siapMuni{
			code:     code,
			provCode: normalizeTwoDigitCode(r[1]),
			name:     strings.TrimSpace(r[2]),
		}
	}
	if len(geo.muniByCode) == 0 {
		return nil, nil, &UpstreamError{Message: "CH_MUNICIPIOS.txt contains no valid municipality lookup rows"}
	}
	if badMuni > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in CH_MUNICIPIOS.txt", badMuni))
	}

	return geo, warnings, nil
}

// municipalityCatalog returns every municipality of the lookup file.
func (g *siapGeoLookups) municipalityCatalog() []municipalityLabel {
	out := make([]municipalityLabel, 0, len(g.muniByCode))
	for code, m := range g.muniByCode {
		if ine := ineMunicipalityCode(code); ine != "" {
			out = append(out, municipalityLabel{ine: ine, name: m.name})
		}
	}
	return out
}

// --- SIAP Primary Care 2026 Parser ---

type parsedAP struct {
	centers  []PrimaryCareCenter
	zones    []HealthZone
	warnings []string
	munis    []municipalityLabel
}

type siapArea struct {
	code     string
	name     string
	ccaaCode string
	provCode string
}

type siapZoneRaw struct {
	code     string
	areaCode string
	name     string
}

func parseAP2026Zip(zipBytes []byte) (*parsedAP, error) {
	files, err := extractZipMembers(zipBytes, map[string]bool{
		"SIAP_CENTROS.txt":       true,
		"SIAP_ZONABASICA.txt":    true,
		"SIAP_AREASALUD_CD.txt":  true,
		"CH_MUNICIPIOS.txt":      true,
		"SIAP_PROVINCIAS.txt":    true,
		"SIAP_CCAA.txt":          true,
		"SIAP_TIPOCENTRO.txt":    false,
		"SIAP_MOD_GESTIONES.txt": false,
		"SIAP_ACRED_DOCEN.txt":   false,
	})
	if err != nil {
		return nil, err
	}

	geo, warnings, err := parseSIAPGeoLookups(files)
	if err != nil {
		return nil, err
	}

	// Parse health areas (4 cols: area_code; area_name; ccaa_code; prov_code).
	areaRows, err := readDelimitedLatin1(files["SIAP_AREASALUD_CD.txt"], ';')
	if err != nil {
		return nil, &UpstreamError{Message: "failed to parse SIAP_AREASALUD_CD.txt"}
	}
	areasByCode := make(map[string]siapArea, len(areaRows))
	badAreas := 0
	for _, r := range areaRows {
		if len(r) != 4 || strings.TrimSpace(r[0]) == "" {
			badAreas++
			continue
		}
		code := strings.TrimSpace(r[0])
		areasByCode[code] = siapArea{
			code:     code,
			name:     strings.TrimSpace(r[1]),
			ccaaCode: normalizeTwoDigitCode(r[2]),
			provCode: normalizeTwoDigitCode(r[3]),
		}
	}
	if len(areasByCode) == 0 {
		return nil, &UpstreamError{Message: "SIAP_AREASALUD_CD.txt contains no valid health areas"}
	}
	if badAreas > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in SIAP_AREASALUD_CD.txt", badAreas))
	}

	// Parse basic health zones (3 cols: zone_code; area_code; zone_name).
	zoneRows, err := readDelimitedLatin1(files["SIAP_ZONABASICA.txt"], ';')
	if err != nil {
		return nil, &UpstreamError{Message: "failed to parse SIAP_ZONABASICA.txt"}
	}
	zonesRaw := make([]siapZoneRaw, 0, len(zoneRows))
	zoneNameByCode := make(map[string]string, len(zoneRows))
	badZones := 0
	for _, r := range zoneRows {
		if len(r) != 3 || strings.TrimSpace(r[0]) == "" || strings.TrimSpace(r[2]) == "" {
			badZones++
			continue
		}
		z := siapZoneRaw{
			code:     strings.TrimSpace(r[0]),
			areaCode: strings.TrimSpace(r[1]),
			name:     strings.TrimSpace(r[2]),
		}
		zonesRaw = append(zonesRaw, z)
		zoneNameByCode[z.code] = z.name
	}
	if len(zonesRaw) == 0 {
		return nil, &UpstreamError{Message: "SIAP_ZONABASICA.txt contains no valid health zones"}
	}
	if badZones > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in SIAP_ZONABASICA.txt", badZones))
	}

	// Optional lookups: center types, management modes, teaching accreditation specialties.
	typeByCode := make(map[string]string)
	loadOptionalLookup := func(member string, dst map[string]string) {
		raw, ok := files[member]
		if !ok {
			return
		}
		rows, rerr := readDelimitedLatin1(raw, ';')
		if rerr != nil {
			warnings = append(warnings, fmt.Sprintf("failed to parse optional %s; lookup values will be omitted", member))
			return
		}
		bad := 0
		for _, r := range rows {
			if len(r) != 2 || strings.TrimSpace(r[0]) == "" {
				bad++
				continue
			}
			dst[strings.TrimSpace(r[0])] = strings.TrimSpace(r[1])
		}
		if bad > 0 {
			warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in %s", bad, member))
		}
	}
	loadOptionalLookup("SIAP_TIPOCENTRO.txt", typeByCode)
	modeByCode := make(map[string]string)
	loadOptionalLookup("SIAP_MOD_GESTIONES.txt", modeByCode)
	acredByCenter := make(map[string]string)
	loadOptionalLookup("SIAP_ACRED_DOCEN.txt", acredByCenter)

	// Parse primary care centers (14 cols, headerless).
	centerRows, err := readDelimitedLatin1(files["SIAP_CENTROS.txt"], ';')
	if err != nil {
		return nil, &UpstreamError{Message: "failed to parse SIAP_CENTROS.txt"}
	}
	centers := make([]PrimaryCareCenter, 0, len(centerRows))
	zoneCenterCount := make(map[string]int, len(zonesRaw))
	badCenters := 0
	badTeachingFlag := 0

	for _, r := range centerRows {
		if len(r) != 14 {
			badCenters++
			continue
		}
		centerID := strings.TrimSpace(r[0])
		name := strings.TrimSpace(r[4])
		if centerID == "" || name == "" {
			badCenters++
			continue
		}
		areaCode := strings.TrimSpace(r[1])
		zoneCode := strings.TrimSpace(r[2])
		typeCode := strings.TrimSpace(r[3])
		muniCode := padMunicipalityCode(r[10])
		modeCode := strings.TrimSpace(r[13])

		teaching, okTeach := parseYesNo(r[9])
		if !okTeach {
			badTeachingFlag++
		}

		area := areasByCode[areaCode]
		var muniName, provCode, provName, ccaaCode, ccaaName string
		if m, ok := geo.muniByCode[muniCode]; ok {
			muniName = m.name
			provCode = m.provCode
		}
		if provCode == "" {
			provCode = area.provCode
		}
		if p, ok := geo.provByCode[provCode]; ok {
			provName = p.name
			ccaaCode = p.ccaaCode
		}
		if ccaaCode == "" {
			ccaaCode = area.ccaaCode
		}
		if cname, ok := geo.ccaaByCode[ccaaCode]; ok {
			ccaaName = cname
		}

		c := PrimaryCareCenter{
			CenterID:            centerID,
			CCN:                 strings.TrimSpace(r[5]),
			Name:                name,
			CenterTypeCode:      typeCode,
			CenterType:          typeByCode[typeCode],
			HealthAreaCode:      areaCode,
			HealthArea:          area.name,
			BasicHealthZoneCode: zoneCode,
			BasicHealthZone:     zoneNameByCode[zoneCode],
			Address:             strings.TrimSpace(r[6]),
			Locality:            strings.TrimSpace(r[7]),
			MunicipalityCode:    muniCode,
			MunicipalityINECode: ineMunicipalityCode(muniCode),
			Municipality:        muniName,
			ProvinceCode:        provCode,
			Province:            provName,
			CCAACode:            ccaaCode,
			CCAA:                ccaaName,
			PostalCode:          strings.TrimSpace(r[11]),
			Phone:               strings.TrimSpace(r[8]),
			TeachingAccredited:  teaching,
			TeachingSpecialties: acredByCenter[centerID],
			ManagingEntity:      strings.TrimSpace(r[12]),
			ManagementModeCode:  modeCode,
			ManagementMode:      modeByCode[modeCode],
		}
		centers = append(centers, c)
		if zoneCode != "" {
			zoneCenterCount[zoneCode]++
		}
	}
	if len(centers) == 0 {
		return nil, &UpstreamError{Message: "all center rows in SIAP_CENTROS.txt were malformed or unusable"}
	}
	if badCenters > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in SIAP_CENTROS.txt", badCenters))
	}
	if badTeachingFlag > 0 {
		warnings = append(warnings, fmt.Sprintf("omitted unrecognized teaching flag on %d center row(s)", badTeachingFlag))
	}

	zones := make([]HealthZone, 0, len(zonesRaw))
	for _, zr := range zonesRaw {
		area := areasByCode[zr.areaCode]
		provCode := area.provCode
		var provName string
		ccaaCode := area.ccaaCode
		if p, ok := geo.provByCode[provCode]; ok {
			provName = p.name
			if ccaaCode == "" {
				ccaaCode = p.ccaaCode
			}
		}
		ccaaName := geo.ccaaByCode[ccaaCode]
		cnt := zoneCenterCount[zr.code]
		zones = append(zones, HealthZone{
			ZoneCode:       zr.code,
			ZoneName:       zr.name,
			HealthAreaCode: zr.areaCode,
			HealthArea:     area.name,
			ProvinceCode:   provCode,
			Province:       provName,
			CCAACode:       ccaaCode,
			CCAA:           ccaaName,
			CenterCount:    intPtr(cnt),
		})
	}

	return &parsedAP{
		centers:  centers,
		zones:    zones,
		warnings: warnings,
		munis:    geo.municipalityCatalog(),
	}, nil
}

// --- DUE 2025 Parser ---

type parsedDUE struct {
	devices  []EmergencyDevice
	warnings []string
	munis    []municipalityLabel
}

func parseDUE2025Zip(zipBytes []byte) (*parsedDUE, error) {
	files, err := extractZipMembers(zipBytes, map[string]bool{
		"SIAP_DISP_EXTRAS.txt": true,
		"CH_MUNICIPIOS.txt":    true,
		"SIAP_PROVINCIAS.txt":  true,
		"SIAP_CCAA.txt":        true,
	})
	if err != nil {
		return nil, err
	}

	geo, warnings, err := parseSIAPGeoLookups(files)
	if err != nil {
		return nil, err
	}

	rows, err := readDelimitedLatin1(files["SIAP_DISP_EXTRAS.txt"], ';')
	if err != nil {
		return nil, &UpstreamError{Message: "failed to parse SIAP_DISP_EXTRAS.txt"}
	}
	devices := make([]EmergencyDevice, 0, len(rows))
	badRows := 0

	for _, r := range rows {
		if len(r) != 11 {
			badRows++
			continue
		}
		id := strings.TrimSpace(r[0])
		name := strings.TrimSpace(r[2])
		if id == "" || name == "" {
			badRows++
			continue
		}
		muniCode := padMunicipalityCode(r[8])
		var muniName, provCode, provName, ccaaCode, ccaaName string
		if m, ok := geo.muniByCode[muniCode]; ok {
			muniName = m.name
			provCode = m.provCode
		}
		if p, ok := geo.provByCode[provCode]; ok {
			provName = p.name
			ccaaCode = p.ccaaCode
		}
		if cname, ok := geo.ccaaByCode[ccaaCode]; ok {
			ccaaName = cname
		}

		devices = append(devices, EmergencyDevice{
			DeviceID:            id,
			DeviceType:          strings.TrimSpace(r[1]),
			Name:                name,
			PostalCode:          strings.TrimSpace(r[3]),
			Locality:            strings.TrimSpace(r[4]),
			Phone:               strings.TrimSpace(r[5]),
			DeviceTypeShort:     strings.TrimSpace(r[6]),
			Schedule:            strings.TrimSpace(r[7]),
			MunicipalityCode:    muniCode,
			MunicipalityINECode: ineMunicipalityCode(muniCode),
			Municipality:        muniName,
			ProvinceCode:        provCode,
			Province:            provName,
			CCAACode:            ccaaCode,
			CCAA:                ccaaName,
			DeviceCategory:      strings.TrimSpace(r[9]),
			Address:             strings.TrimSpace(r[10]),
		})
	}
	if len(devices) == 0 {
		return nil, &UpstreamError{Message: "all emergency device rows in SIAP_DISP_EXTRAS.txt were malformed or unusable"}
	}
	if badRows > 0 {
		warnings = append(warnings, fmt.Sprintf("skipped %d malformed row(s) in SIAP_DISP_EXTRAS.txt", badRows))
	}

	return &parsedDUE{
		devices:  devices,
		warnings: warnings,
		munis:    geo.municipalityCatalog(),
	}, nil
}
