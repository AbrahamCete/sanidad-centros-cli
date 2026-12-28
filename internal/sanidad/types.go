package sanidad

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultBaseURL      = "https://www.sanidad.gob.es"
	MicrodataPrefix     = "/estadEstudios/estadisticas/microdatos/"
	PathCNH2024         = MicrodataPrefix + "CatalogoNacionalHospitales/CNH_2024.zip"
	PathCNHMetadata2024 = MicrodataPrefix + "CatalogoNacionalHospitales/metadatos_2024.zip"
	PathAP2026          = MicrodataPrefix + "CatCentrosAP/2026_C__Catalogo_de_Centros_AP_txt.zip"
	PathDUE2025         = MicrodataPrefix + "CatDUE/2025_C__Catalogo_de_disp_urg_txt.zip"

	SnapshotYearCNH = 2024
	SnapshotYearAP  = 2026
	SnapshotYearDUE = 2025

	SourceAttribution = "Ministerio de Sanidad (sanidad.gob.es)"
	LegalNotice       = "Public microdata from Spain's Ministry of Health (sanidad.gob.es). Annual snapshot; no explicit SPDX license is included inside the ZIP archives. Subject to the Ministry of Health legal notice (https://www.sanidad.gob.es/avisoLegal/home.htm)."

	DefaultLimit = 50
	MaxLimit     = 15000
	MaxOffset    = 100000
	MaxFilterLen = 200
)

// ValidationError indicates invalid user input, CLI flags, or configuration (exit code 2).
type ValidationError struct {
	Message string
	// UnknownPlace marks a CCAA, province, or municipality filter that names no place.
	UnknownPlace bool
}

func (e *ValidationError) Error() string { return e.Message }

// NotFoundError indicates a requested record does not exist (exit code 3).
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string { return e.Message }

// UpstreamError indicates a network, HTTP, ZIP, or upstream schema failure (exit code 1).
type UpstreamError struct {
	StatusCode int
	RetryAfter string
	Blocked    bool
	Message    string
}

func (e *UpstreamError) Error() string { return e.Message }

// DatasetInfo describes an official Ministry of Health microdata ZIP snapshot.
type DatasetInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	SnapshotYear int      `json:"snapshot_year"`
	URL          string   `json:"url"`
	Encoding     string   `json:"encoding"`
	Format       string   `json:"format"`
	Members      []string `json:"members"`
	Description  string   `json:"description"`
	// ReferenceOnly marks published documentation that no command reads.
	ReferenceOnly bool `json:"reference_only,omitempty"`
}

// DatasetsResult is returned by ListDatasets.
type DatasetsResult struct {
	Source           string        `json:"source"`
	LegalNotice      string        `json:"legal_notice"`
	LoopbackOverride bool          `json:"loopback_override,omitempty"`
	Count            int           `json:"count"`
	Datasets         []DatasetInfo `json:"datasets"`
}

// HospitalEquipment holds high-technology equipment counts from ESTRUCTURA FUNCIONAL.txt.
// Missing or "DC" (aggregated at hospital complex level) values remain nil; never fabricated as 0.
type HospitalEquipment struct {
	TAC               *int `json:"tac,omitempty"`
	RMN               *int `json:"rmn,omitempty"`
	GammaCamera       *int `json:"gamma_camera,omitempty"`
	Hemodynamics      *int `json:"hemodynamics,omitempty"`
	DigitalAngio      *int `json:"digital_angiography,omitempty"`
	Lithotripsy       *int `json:"lithotripsy,omitempty"`
	CobaltBomb        *int `json:"cobalt_bomb,omitempty"`
	LinearAccelerator *int `json:"linear_accelerator,omitempty"`
	SPECT             *int `json:"spect,omitempty"`
	PET               *int `json:"pet,omitempty"`
	Mammography       *int `json:"mammography,omitempty"`
	BoneDensitometry  *int `json:"bone_densitometry,omitempty"`
	Dialysis          *int `json:"dialysis,omitempty"`
}

// HospitalFunctionalStructure holds optional functional structure enrichment for a hospital.
type HospitalFunctionalStructure struct {
	TeachingAccredited *bool              `json:"teaching_accredited,omitempty"`
	AgreementCode      string             `json:"agreement_code,omitempty"`
	AgreementType      string             `json:"agreement_type,omitempty"`
	IsComplex          *bool              `json:"is_complex,omitempty"`
	ComplexAggregated  bool               `json:"complex_aggregated,omitempty"`
	Equipment          *HospitalEquipment `json:"equipment,omitempty"`
}

// Hospital represents one hospital record from CNH 2024 (DIRECTORIO DE CENTROS.txt).
type Hospital struct {
	CCN                 string                       `json:"ccn,omitempty"`
	CODCNH              string                       `json:"codcnh"`
	Name                string                       `json:"name"`
	Address             string                       `json:"address,omitempty"`
	Phone               string                       `json:"phone,omitempty"`
	MunicipalityCode    string                       `json:"municipality_code,omitempty"`
	MunicipalityINECode string                       `json:"municipality_ine_code,omitempty"`
	Municipality        string                       `json:"municipality,omitempty"`
	ProvinceCode        string                       `json:"province_code,omitempty"`
	Province            string                       `json:"province,omitempty"`
	CCAACode            string                       `json:"ccaa_code,omitempty"`
	CCAA                string                       `json:"ccaa,omitempty"`
	PostalCode          string                       `json:"postal_code,omitempty"`
	Beds                *int                         `json:"beds,omitempty"`
	ClassCode           string                       `json:"class_code,omitempty"`
	Class               string                       `json:"class,omitempty"`
	DependencyCode      string                       `json:"dependency_code,omitempty"`
	Dependency          string                       `json:"dependency,omitempty"`
	PartOfComplex       *bool                        `json:"part_of_complex,omitempty"`
	ComplexCode         string                       `json:"complex_code,omitempty"`
	ComplexName         string                       `json:"complex_name,omitempty"`
	NewThisYear         *bool                        `json:"new_this_year,omitempty"`
	Email               string                       `json:"email,omitempty"`
	FunctionalStructure *HospitalFunctionalStructure `json:"functional_structure,omitempty"`
}

// HospitalSearchFilter configures hospital search queries.
type HospitalSearchFilter struct {
	CCAA         string
	Province     string
	Municipality string
	Class        string
	Dependency   string
	MinBeds      *int
	Query        string
	Limit        int
	Offset       int
}

// HospitalsResult is the structured response for hospital search queries.
type HospitalsResult struct {
	Dataset          string     `json:"dataset"`
	SnapshotYear     int        `json:"snapshot_year"`
	Source           string     `json:"source"`
	SourceURL        string     `json:"source_url"`
	LegalNotice      string     `json:"legal_notice"`
	LoopbackOverride bool       `json:"loopback_override,omitempty"`
	FetchedAt        string     `json:"fetched_at"`
	Cached           bool       `json:"cached"`
	TotalInDataset   int        `json:"total_in_dataset"`
	TotalMatching    int        `json:"total_matching"`
	Count            int        `json:"count"`
	Limit            int        `json:"limit"`
	Offset           int        `json:"offset"`
	Warnings         []string   `json:"warnings,omitempty"`
	Notes            []string   `json:"notes,omitempty"`
	Hospitals        []Hospital `json:"hospitals"`
}

// HospitalDetailResult is the structured response for single hospital lookup by CODCNH.
type HospitalDetailResult struct {
	Dataset          string   `json:"dataset"`
	SnapshotYear     int      `json:"snapshot_year"`
	Source           string   `json:"source"`
	SourceURL        string   `json:"source_url"`
	LegalNotice      string   `json:"legal_notice"`
	LoopbackOverride bool     `json:"loopback_override,omitempty"`
	FetchedAt        string   `json:"fetched_at"`
	Cached           bool     `json:"cached"`
	Warnings         []string `json:"warnings,omitempty"`
	Hospital         Hospital `json:"hospital"`
}

// PrimaryCareCenter represents one primary care center from SIAP AP 2026 (SIAP_CENTROS.txt).
type PrimaryCareCenter struct {
	CenterID            string `json:"center_id"`
	CCN                 string `json:"ccn,omitempty"`
	Name                string `json:"name"`
	CenterTypeCode      string `json:"center_type_code,omitempty"`
	CenterType          string `json:"center_type,omitempty"`
	HealthAreaCode      string `json:"health_area_code,omitempty"`
	HealthArea          string `json:"health_area,omitempty"`
	BasicHealthZoneCode string `json:"basic_health_zone_code,omitempty"`
	BasicHealthZone     string `json:"basic_health_zone,omitempty"`
	Address             string `json:"address,omitempty"`
	Locality            string `json:"locality,omitempty"`
	MunicipalityCode    string `json:"municipality_code,omitempty"`
	MunicipalityINECode string `json:"municipality_ine_code,omitempty"`
	Municipality        string `json:"municipality,omitempty"`
	ProvinceCode        string `json:"province_code,omitempty"`
	Province            string `json:"province,omitempty"`
	CCAACode            string `json:"ccaa_code,omitempty"`
	CCAA                string `json:"ccaa,omitempty"`
	PostalCode          string `json:"postal_code,omitempty"`
	Phone               string `json:"phone,omitempty"`
	TeachingAccredited  *bool  `json:"teaching_accredited,omitempty"`
	TeachingSpecialties string `json:"teaching_specialties,omitempty"`
	ManagingEntity      string `json:"managing_entity,omitempty"`
	ManagementModeCode  string `json:"management_mode_code,omitempty"`
	ManagementMode      string `json:"management_mode,omitempty"`
}

// PrimaryCareFilter configures primary care center queries.
type PrimaryCareFilter struct {
	CCAA         string
	Province     string
	Municipality string
	Area         string
	Zone         string
	Type         string
	Teaching     *bool
	Query        string
	Limit        int
	Offset       int
}

// PrimaryCareResult is the structured response for primary care searches.
type PrimaryCareResult struct {
	Dataset          string              `json:"dataset"`
	SnapshotYear     int                 `json:"snapshot_year"`
	Source           string              `json:"source"`
	SourceURL        string              `json:"source_url"`
	LegalNotice      string              `json:"legal_notice"`
	LoopbackOverride bool                `json:"loopback_override,omitempty"`
	FetchedAt        string              `json:"fetched_at"`
	Cached           bool                `json:"cached"`
	TotalInDataset   int                 `json:"total_in_dataset"`
	TotalMatching    int                 `json:"total_matching"`
	Count            int                 `json:"count"`
	Limit            int                 `json:"limit"`
	Offset           int                 `json:"offset"`
	Warnings         []string            `json:"warnings,omitempty"`
	Notes            []string            `json:"notes,omitempty"`
	Centers          []PrimaryCareCenter `json:"centers"`
}

// HealthZone represents one basic health zone from SIAP AP 2026 (SIAP_ZONABASICA.txt).
type HealthZone struct {
	ZoneCode       string `json:"zone_code"`
	ZoneName       string `json:"zone_name"`
	HealthAreaCode string `json:"health_area_code,omitempty"`
	HealthArea     string `json:"health_area,omitempty"`
	ProvinceCode   string `json:"province_code,omitempty"`
	Province       string `json:"province,omitempty"`
	CCAACode       string `json:"ccaa_code,omitempty"`
	CCAA           string `json:"ccaa,omitempty"`
	CenterCount    *int   `json:"center_count,omitempty"`
}

// HealthZonesFilter configures basic health zone queries.
type HealthZonesFilter struct {
	CCAA     string
	Province string
	Area     string
	Query    string
	Limit    int
	Offset   int
}

// HealthZonesResult is the structured response for basic health zone queries.
type HealthZonesResult struct {
	Dataset          string       `json:"dataset"`
	SnapshotYear     int          `json:"snapshot_year"`
	Source           string       `json:"source"`
	SourceURL        string       `json:"source_url"`
	LegalNotice      string       `json:"legal_notice"`
	LoopbackOverride bool         `json:"loopback_override,omitempty"`
	FetchedAt        string       `json:"fetched_at"`
	Cached           bool         `json:"cached"`
	TotalInDataset   int          `json:"total_in_dataset"`
	TotalMatching    int          `json:"total_matching"`
	Count            int          `json:"count"`
	Limit            int          `json:"limit"`
	Offset           int          `json:"offset"`
	Warnings         []string     `json:"warnings,omitempty"`
	Notes            []string     `json:"notes,omitempty"`
	Zones            []HealthZone `json:"zones"`
}

// EmergencyDevice represents one emergency care device from DUE 2025 (SIAP_DISP_EXTRAS.txt).
type EmergencyDevice struct {
	DeviceID            string `json:"device_id"`
	Name                string `json:"name"`
	DeviceType          string `json:"device_type,omitempty"`
	DeviceTypeShort     string `json:"device_type_short,omitempty"`
	DeviceCategory      string `json:"device_category,omitempty"`
	Schedule            string `json:"schedule,omitempty"`
	Address             string `json:"address,omitempty"`
	PostalCode          string `json:"postal_code,omitempty"`
	Locality            string `json:"locality,omitempty"`
	MunicipalityCode    string `json:"municipality_code,omitempty"`
	MunicipalityINECode string `json:"municipality_ine_code,omitempty"`
	Municipality        string `json:"municipality,omitempty"`
	ProvinceCode        string `json:"province_code,omitempty"`
	Province            string `json:"province,omitempty"`
	CCAACode            string `json:"ccaa_code,omitempty"`
	CCAA                string `json:"ccaa,omitempty"`
	Phone               string `json:"phone,omitempty"`
}

// EmergencyDevicesFilter configures emergency care device queries.
type EmergencyDevicesFilter struct {
	CCAA         string
	Province     string
	Municipality string
	Type         string
	Query        string
	Limit        int
	Offset       int
}

// EmergencyDevicesResult is the structured response for emergency device queries.
type EmergencyDevicesResult struct {
	Dataset          string            `json:"dataset"`
	SnapshotYear     int               `json:"snapshot_year"`
	Source           string            `json:"source"`
	SourceURL        string            `json:"source_url"`
	LegalNotice      string            `json:"legal_notice"`
	LoopbackOverride bool              `json:"loopback_override,omitempty"`
	FetchedAt        string            `json:"fetched_at"`
	Cached           bool              `json:"cached"`
	TotalInDataset   int               `json:"total_in_dataset"`
	TotalMatching    int               `json:"total_matching"`
	Count            int               `json:"count"`
	Limit            int               `json:"limit"`
	Offset           int               `json:"offset"`
	Warnings         []string          `json:"warnings,omitempty"`
	Notes            []string          `json:"notes,omitempty"`
	Devices          []EmergencyDevice `json:"devices"`
}

// HasControlChars reports whether s contains ASCII controls, C1 controls, BiDi overrides/isolates,
// or Unicode line/paragraph separators.
func HasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == 0x061c || r == 0x200e || r == 0x200f ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x2028 || r == 0x2029 {
			return true
		}
	}
	return false
}

// StripControlAndBiDi removes ASCII/C1 controls, BiDi formatting runes, and Unicode line separators.
func StripControlAndBiDi(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			r == 0x061c || r == 0x200e || r == 0x200f ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x2028 || r == 0x2029 {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	reURL        = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>]+`)
	reAuth       = regexp.MustCompile(`(?i)\bauthorization\s*[:=]\s*[^\r\n,;]+`)
	reBareBearer = regexp.MustCompile(`(?i)\bbearer\s+[^\s,;]+`)
	reBearer     = regexp.MustCompile(`(?i)\b(bearer|token|apikey|api_key|password|secret)\s*[:=]\s*[^\s,;]+`)
)

// RedactSensitive strips control/BiDi runes first so injected formatting cannot split patterns,
// then redacts URLs and credential-like tokens from diagnostic messages.
func RedactSensitive(s string) string {
	clean := StripControlAndBiDi(s)
	clean = reURL.ReplaceAllString(clean, "[redacted-url]")
	clean = reAuth.ReplaceAllString(clean, "Authorization=[redacted]")
	clean = reBareBearer.ReplaceAllString(clean, "Bearer=[redacted]")
	clean = reBearer.ReplaceAllString(clean, "$1=[redacted]")
	return strings.TrimSpace(clean)
}

// FoldSearch normalizes text for accent- and case-insensitive matching across Spanish,
// Catalan, Galician, Basque, and Latin-1 names (e.g. "Ávila" == "avila", "A Coruña" == "a coruna").
func FoldSearch(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		r = foldLatinRune(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func foldLatinRune(r rune) rune {
	switch r {
	case 'á', 'à', 'ä', 'â', 'ã', 'å':
		return 'a'
	case 'é', 'è', 'ë', 'ê':
		return 'e'
	case 'í', 'ì', 'ï', 'î':
		return 'i'
	case 'ó', 'ò', 'ö', 'ô', 'õ', 'ø':
		return 'o'
	case 'ú', 'ù', 'ü', 'û':
		return 'u'
	case 'ñ':
		return 'n'
	case 'ç':
		return 'c'
	case 'ý', 'ÿ':
		return 'y'
	default:
		return r
	}
}

// ValidateFilterText checks that an optional user filter is valid UTF-8, free of control/BiDi chars,
// bounded in length, and does not fold to an empty string when non-empty.
func ValidateFilterText(name, val string) (string, error) {
	if !utf8.ValidString(val) {
		return "", &ValidationError{Message: fmt.Sprintf("%s must be valid UTF-8", name)}
	}
	if HasControlChars(val) {
		return "", &ValidationError{Message: fmt.Sprintf("%s must not contain control or formatting characters", name)}
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "", &ValidationError{Message: fmt.Sprintf("%s must not be empty", name)}
	}
	if utf8.RuneCountInString(trimmed) > MaxFilterLen {
		return "", &ValidationError{Message: fmt.Sprintf("%s exceeds maximum length of %d characters", name, MaxFilterLen)}
	}
	if FoldSearch(trimmed) == "" {
		return "", &ValidationError{Message: fmt.Sprintf("%s must contain at least one letter or digit", name)}
	}
	return trimmed, nil
}

// ValidateCODCNH validates a CNH hospital code (digits only, 1..12 chars).
func ValidateCODCNH(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", &ValidationError{Message: "codcnh must be valid UTF-8"}
	}
	if HasControlChars(raw) {
		return "", &ValidationError{Message: "codcnh must not contain control characters"}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &ValidationError{Message: "codcnh is required"}
	}
	if len(trimmed) > 12 {
		return "", &ValidationError{Message: "codcnh must be 1 to 12 ASCII digits"}
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return "", &ValidationError{Message: "codcnh must contain ASCII digits only (for example, 310121)"}
		}
	}
	return trimmed, nil
}

// ParseStrictBase10Int parses an unsigned ASCII base-10 integer (no sign, whitespace, hex, or underscores).
func ParseStrictBase10Int(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty integer")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("must be a non-negative base-10 integer")
		}
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 || v > math.MaxInt {
		return 0, errors.New("integer out of range")
	}
	return int(v), nil
}

// ParseExactJSONInt64 parses an exact JSON integer token without accepting floats,
// scientific notation, leading zeros, or leading plus signs.
func ParseExactJSONInt64(raw []byte) (int64, error) {
	b := bytes.Trim(raw, " \t\r\n")
	if len(b) == 0 {
		return 0, errors.New("empty JSON number")
	}
	i := 0
	if b[0] == '-' {
		i = 1
		if len(b) == 1 {
			return 0, errors.New("invalid JSON integer")
		}
	}
	if len(b)-i > 1 && b[i] == '0' {
		return 0, errors.New("leading zeros are not allowed")
	}
	for ; i < len(b); i++ {
		if b[i] < '0' || b[i] > '9' {
			return 0, errors.New("expected exact integer")
		}
	}
	return strconv.ParseInt(string(b), 10, 64)
}

// normalizeTwoDigitCode normalizes numeric codes 1..99 to 2-digit zero-padded form ("01".."99").
// Non-numeric strings are returned trimmed unchanged.
func normalizeTwoDigitCode(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	n, err := ParseStrictBase10Int(s)
	if err != nil {
		return s
	}
	if n >= 1 && n <= 99 {
		return fmt.Sprintf("%02d", n)
	}
	return s
}

func boolPtr(b bool) *bool { return &b }
func intPtr(n int) *int    { return &n }
