package sanidad

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Place filters. The Ministry files spell the same place in different ways ("A Coruña" and
// "CORUÑA, A", "Vizcaya" and "BIZKAIA"), so every filter is reduced to INE codes and rows
// are compared by code, never by a substring of their label.

// provinceNames lists the accepted spellings of each province by INE code.
var provinceNames = map[string]string{
	"01": "Araba/Álava", "02": "Albacete", "03": "Alicante/Alacant", "04": "Almería", "05": "Ávila", "06": "Badajoz",
	"07": "Illes Balears/Islas Baleares/Baleares/Balears/Balears, Illes", "08": "Barcelona", "09": "Burgos", "10": "Cáceres", "11": "Cádiz",
	"12": "Castellón/Castelló/Castellón de la Plana/Castelló de la Plana", "13": "Ciudad Real", "14": "Córdoba",
	"15": "A Coruña/La Coruña/Coruña", "16": "Cuenca", "17": "Girona/Gerona", "18": "Granada", "19": "Guadalajara",
	"20": "Gipuzkoa/Guipúzcoa", "21": "Huelva", "22": "Huesca", "23": "Jaén", "24": "León", "25": "Lleida/Lérida",
	"26": "La Rioja/Rioja", "27": "Lugo", "28": "Madrid/Comunidad de Madrid", "29": "Málaga", "30": "Murcia/Región de Murcia",
	"31": "Navarra/Nafarroa/Comunidad Foral de Navarra", "32": "Ourense/Orense", "33": "Asturias/Principado de Asturias",
	"34": "Palencia", "35": "Las Palmas/Palmas/Las Palmas de Gran Canaria", "36": "Pontevedra", "37": "Salamanca",
	"38": "Santa Cruz de Tenerife/Tenerife", "39": "Cantabria", "40": "Segovia", "41": "Sevilla", "42": "Soria",
	"43": "Tarragona", "44": "Teruel", "45": "Toledo", "46": "Valencia/València", "47": "Valladolid", "48": "Bizkaia/Vizcaya",
	"49": "Zamora", "50": "Zaragoza", "51": "Ceuta", "52": "Melilla",
}

const (
	ccaaCeuta     = "18"
	ccaaMelilla   = "19"
	provCeuta     = "51"
	provMelilla   = "52"
	ingesaGrouped = "18+19"
)

// ccaaNames lists the accepted spellings of each autonomous community by INE code,
// including the abbreviations and inversions printed by the Ministry files.
var ccaaNames = map[string]string{
	"01": "Andalucía", "02": "Aragón", "03": "Asturias/Principado de Asturias/Ppdo. de Asturias/Asturias (Principado de)",
	"04": "Illes Balears/Islas Baleares/Baleares/Balears/Balears, Illes/Baleares (Islas)", "05": "Canarias/Islas Canarias", "06": "Cantabria",
	"07": "Castilla y León/Castilla-León", "08": "Castilla-La Mancha/Castilla y La Mancha", "09": "Cataluña/Catalunya",
	"10": "Comunidad Valenciana/Comunitat Valenciana/Valenciana/Valencia/València/País Valencià", "11": "Extremadura",
	"12": "Galicia/Galiza", "13": "Madrid/Comunidad de Madrid/Madrid (Comunidad de)",
	"14": "Murcia/Región de Murcia/Murcia (Región de)",
	"15": "Navarra/Nafarroa/Comunidad Foral de Navarra/C. Foral de Navarra/Navarra (Comunidad Foral de)",
	"16": "País Vasco/Euskadi", "17": "La Rioja/Rioja", ccaaCeuta: "Ceuta/Ciudad Autónoma de Ceuta",
	ccaaMelilla:   "Melilla/Ciudad Autónoma de Melilla",
	ingesaGrouped: "Ceuta y Melilla/Ceuta y Melilla (INGESA)/INGESA",
}

type territoryIndex struct {
	codes  map[string]string // folded spelling -> INE code
	labels []string          // preferred spelling of each territory, for suggestions
}

func newTerritoryIndex(names map[string]string) territoryIndex {
	idx := territoryIndex{codes: map[string]string{}}
	for code, spellings := range names {
		list := strings.Split(spellings, "/")
		idx.labels = append(idx.labels, list[0])
		for _, s := range list {
			idx.codes[foldPlace(s)] = code
		}
	}
	slices.Sort(idx.labels)
	return idx
}

var (
	provinceIndex = newTerritoryIndex(provinceNames)
	ccaaIndex     = newTerritoryIndex(ccaaNames)
)

// resolve returns the INE code of a territory given by code or by any known spelling.
func (idx territoryIndex) resolve(field, raw string, maxCode int) (string, error) {
	if n, err := ParseStrictBase10Int(raw); err == nil {
		if len(raw) <= 2 && n >= 1 && n <= maxCode {
			return fmt.Sprintf("%02d", n), nil
		}
		return "", newPlaceError(fmt.Sprintf("%s code %q is not valid; expected 01 to %d", field, raw, maxCode))
	}
	code := ""
	for i, part := range append([]string{raw}, strings.Split(raw, "/")...) {
		for _, name := range placeNames(part) {
			found, ok := idx.codes[name]
			if !ok {
				continue
			}
			if i == 0 {
				return found, nil
			}
			if code != "" && code != found {
				return "", newPlaceError(fmt.Sprintf("%s %q names more than one place", field, raw))
			}
			code = found
		}
	}
	if code != "" {
		return code, nil
	}
	return "", newPlaceError(fmt.Sprintf("unknown %s %q; use an official name or a code from 01 to %d%s", field, raw, maxCode, suggest(raw, idx.labels)))
}

func newPlaceError(msg string) error {
	return &ValidationError{Message: msg, UnknownPlace: true}
}

// foldPlace is FoldSearch for place names: it also accepts decomposed accents and the
// Catalan middle dot.
func foldPlace(s string) string {
	return FoldSearch(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) || r == '·' {
			return -1
		}
		return r
	}, s))
}

var placeArticles = map[string]bool{
	"a": true, "o": true, "as": true, "os": true, "el": true, "la": true, "los": true, "las": true,
	"els": true, "les": true, "l": true, "es": true, "sa": true, "ses": true,
}

// placeNames returns every folded spelling of a label: the label itself, each half of a
// bilingual one ("Elche/Elx"), and the natural order of an inverted one ("Barrios, Los",
// "BARRIOS (LOS)").
func placeNames(label string) []string {
	var out []string
	add := func(s string) {
		if f := foldPlace(s); f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	for _, part := range append([]string{label}, strings.Split(label, "/")...) {
		add(part)
		head, tail, ok := strings.Cut(part, ",")
		if !ok {
			head, tail, ok = strings.Cut(part, "(")
		}
		if ok && placeArticles[foldPlace(tail)] {
			add(tail + " " + head)
		}
	}
	return out
}

func withoutArticle(folded string) string {
	if first, rest, ok := strings.Cut(folded, " "); ok && placeArticles[first] {
		return rest
	}
	return folded
}

// suggest lists up to five labels that contain the text, to help correct a filter.
func suggest(raw string, labels []string) string {
	want := foldPlace(raw)
	if len(want) < 3 {
		return ""
	}
	var found []string
	for _, l := range labels {
		if strings.Contains(foldPlace(l), want) && !slices.Contains(found, l) {
			found = append(found, l)
		}
	}
	if len(found) == 0 {
		return ""
	}
	slices.Sort(found)
	more := ""
	if len(found) > 5 {
		found, more = found[:5], "; ..."
	}
	return " (similar: " + strings.Join(found, "; ") + more + ")"
}

// Municipality codes in the Ministry files have six digits: the five-digit INE code and a
// check digit. The SIAP files drop the leading zero ("10014" for "010014").

// padMunicipalityCode restores the leading zero of a published six-digit code.
func padMunicipalityCode(raw string) string {
	code := strings.TrimSpace(raw)
	if _, err := ParseStrictBase10Int(code); err == nil && len(code) == 5 {
		return "0" + code
	}
	return code
}

// ineMunicipalityCode returns the five-digit INE code of a padded six-digit code.
func ineMunicipalityCode(padded string) string {
	if _, err := ParseStrictBase10Int(padded); err != nil || len(padded) != 6 {
		return ""
	}
	return padded[:5]
}

var ineCheckWeights = [5]string{"0246813579", "0382741596", "0123456789", "0246813579", "0382741596"}

// ineCheckDigit computes the official INE check digit of a five-digit municipality code.
func ineCheckDigit(ine string) byte {
	sum := 0
	for i, weights := range ineCheckWeights {
		sum += int(weights[ine[i]-'0'] - '0')
	}
	return byte('0' + (10-sum%10)%10)
}

// parseMunicipalityCode accepts a five-digit INE code or a six-digit Ministry code and
// returns the INE code. isCode is false when the filter is a name.
func parseMunicipalityCode(raw string) (ine string, isCode bool, err error) {
	if !strings.ContainsFunc(raw, unicode.IsDigit) {
		return "", false, nil
	}
	_, perr := ParseStrictBase10Int(raw)
	if perr != nil || (len(raw) != 5 && len(raw) != 6) {
		return "", true, newPlaceError(fmt.Sprintf("municipality code %q is not valid; expected a 5-digit INE code (28079) or a 6-digit Ministry code (280796)", raw))
	}
	ine = raw[:5]
	if _, ok := provinceNames[ine[:2]]; !ok {
		return "", true, newPlaceError(fmt.Sprintf("municipality code %q is not valid; its first two digits must be a province code from 01 to 52", raw))
	}
	if want := ineCheckDigit(ine); len(raw) == 6 && raw[5] != want {
		return "", true, newPlaceError(fmt.Sprintf("municipality code %q has a wrong check digit; expected %s%c", raw, ine, want))
	}
	return ine, true, nil
}

// municipalityLabel is one municipality published by a dataset.
type municipalityLabel struct {
	ine  string
	name string
}

// placeFilter selects rows by CCAA, province, and municipality.
type placeFilter struct {
	ccaaInput, provinceInput, municipalityInput string

	ccaa     string // INE code, ingesaGrouped, or empty
	province string
	siap     bool // SIAP files group Ceuta and Melilla under CCAA code 18

	ineCode        string          // municipality given by code
	municipalities map[string]bool // INE codes named by the filter; nil without a filter
	labels         map[string]string
	localities     []string // folded names used when no municipality has the name

	matched  int
	seen     map[string]bool
	warnings []string
}

// newPlaceFilter validates the filters that need no data, before any request.
func newPlaceFilter(ccaa, province, municipality string, siap bool) (*placeFilter, error) {
	p := &placeFilter{siap: siap, seen: map[string]bool{}}
	var err error
	if p.ccaaInput, err = validateOptionalFilter("ccaa", ccaa); err != nil {
		return nil, err
	}
	if p.provinceInput, err = validateOptionalFilter("province", province); err != nil {
		return nil, err
	}
	if p.municipalityInput, err = validateOptionalFilter("municipality", municipality); err != nil {
		return nil, err
	}
	if p.ccaaInput != "" {
		if p.ccaa, err = ccaaIndex.resolve("ccaa", p.ccaaInput, 19); err != nil {
			return nil, err
		}
		// Code 18 is the published code of the whole SIAP group; the name "Ceuta" is not.
		if _, nerr := ParseStrictBase10Int(p.ccaaInput); nerr == nil && siap && p.ccaa == ccaaCeuta {
			p.ccaa = ingesaGrouped
		}
	}
	if p.provinceInput != "" {
		if p.province, err = provinceIndex.resolve("province", p.provinceInput, 52); err != nil {
			return nil, err
		}
	}
	if p.municipalityInput != "" {
		if p.ineCode, _, err = parseMunicipalityCode(p.municipalityInput); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// findMunicipalities returns the municipalities with the wanted name. A full name wins;
// only without one may the filter omit the article ("Ejido" for "Ejido, El").
func findMunicipalities(raw string, catalog []municipalityLabel) map[string]bool {
	find := func(text string) map[string]bool {
		names := placeNames(text)
		found := map[string]bool{}
		for _, n := range names {
			if ine, ok := municipalityAliases[n]; ok {
				for _, m := range catalog {
					if m.ine == ine {
						found[ine] = true
					}
				}
			}
		}
		for _, key := range []func(string) string{func(s string) string { return s }, withoutArticle} {
			for _, m := range catalog {
				if slices.ContainsFunc(placeNames(m.name), func(n string) bool { return slices.Contains(names, key(n)) }) {
					found[m.ine] = true
				}
			}
			if len(found) > 0 {
				break
			}
		}
		return found
	}

	halves := strings.Split(raw, "/")
	if len(halves) == 1 {
		return find(raw)
	}
	// Every half of a bilingual name must name the same municipality.
	common := find(halves[0])
	for _, h := range halves[1:] {
		other := find(h)
		for ine := range common {
			if !other[ine] {
				delete(common, ine)
			}
		}
	}
	return common
}

// resolveMunicipality turns the municipality filter into INE codes. complete reports that
// the catalog lists every Spanish municipality, which makes an unknown one an error;
// otherwise it is a warning. localities are the free-text localities of the dataset.
func (p *placeFilter) resolveMunicipality(catalog []municipalityLabel, complete bool, localities []string) error {
	if p.municipalityInput == "" {
		return nil
	}
	p.labels = make(map[string]string, len(catalog))
	names := make([]string, 0, len(catalog))
	for _, m := range catalog {
		p.labels[m.ine] = m.name
		names = append(names, m.name)
	}
	if p.ineCode != "" {
		p.municipalities = map[string]bool{p.ineCode: true}
		if _, ok := p.labels[p.ineCode]; ok {
			return nil
		}
		if complete {
			return newPlaceError(fmt.Sprintf("unknown municipality code %q; no Spanish municipality has INE code %s", p.municipalityInput, p.ineCode))
		}
		p.warnings = append(p.warnings, fmt.Sprintf("no hospital is listed in municipality code %q; check the code or search by province", p.municipalityInput))
		return nil
	}
	p.municipalities = findMunicipalities(p.municipalityInput, catalog)
	if len(p.municipalities) > 0 {
		return nil
	}
	want := placeNames(p.municipalityInput)
	for _, l := range localities {
		if slices.ContainsFunc(placeNames(l), func(n string) bool { return slices.Contains(want, n) }) {
			p.localities = want
			p.warnings = append(p.warnings, fmt.Sprintf("no municipality is named %q; showing rows whose locality has exactly that name", p.municipalityInput))
			return nil
		}
	}
	if complete {
		return newPlaceError(fmt.Sprintf("unknown municipality %q; use its full official name or 5-digit INE code%s", p.municipalityInput, suggest(p.municipalityInput, names)))
	}
	p.warnings = append(p.warnings, fmt.Sprintf("no hospital is listed in a municipality named %q; check the spelling or search by province%s", p.municipalityInput, suggest(p.municipalityInput, names)))
	return nil
}

func (p *placeFilter) matchesCCAA(ccaaCode, provinceCode string) bool {
	switch {
	case p.ccaa == "":
		return true
	case p.ccaa == ingesaGrouped:
		return provinceCode == provCeuta || provinceCode == provMelilla
	case p.siap && p.ccaa == ccaaCeuta:
		return provinceCode == provCeuta
	case p.siap && p.ccaa == ccaaMelilla:
		return provinceCode == provMelilla
	}
	return ccaaCode == p.ccaa
}

// matches reports whether a row is in the selected place, and records it for report.
func (p *placeFilter) matches(ccaaCode, provinceCode, ineCode, locality string) bool {
	if !p.matchesCCAA(ccaaCode, provinceCode) || (p.province != "" && provinceCode != p.province) {
		return false
	}
	if p.localities != nil {
		if !slices.ContainsFunc(placeNames(locality), func(n string) bool { return slices.Contains(p.localities, n) }) {
			return false
		}
	} else if p.municipalityInput != "" {
		if !p.municipalities[ineCode] {
			return false
		}
		p.seen[ineCode] = true
	}
	p.matched++
	return true
}

// report returns the warnings and notes about the place filters once every row was checked.
func (p *placeFilter) report() (warnings, notes []string) {
	warnings = p.warnings
	var given []string
	for _, f := range [][2]string{{"ccaa", p.ccaaInput}, {"province", p.provinceInput}, {"municipality", p.municipalityInput}} {
		if f[1] != "" {
			given = append(given, fmt.Sprintf("%s %q", f[0], f[1]))
		}
	}
	if len(given) > 0 && p.matched == 0 && (len(p.warnings) == 0 || p.localities != nil) {
		warnings = append(warnings, "the place is valid but this dataset has no rows for "+strings.Join(given, " and "))
	}

	if p.siap {
		const grouped = "SIAP catalogs group Ceuta and Melilla under CCAA code 18 (CEUTA y MELILLA (INGESA)); "
		switch p.ccaa {
		case ingesaGrouped:
			notes = append(notes, grouped+"both are included. Use the name Ceuta or Melilla, or province 51 or 52, to separate them.")
		case ccaaCeuta:
			notes = append(notes, grouped+"results were narrowed to Ceuta (province 51).")
		case ccaaMelilla:
			notes = append(notes, grouped+"results were narrowed to Melilla (province 52).")
		}
	}
	if len(p.seen) > 1 {
		var list []string
		for ine := range p.seen {
			province, _, _ := strings.Cut(provinceNames[ine[:2]], "/")
			list = append(list, fmt.Sprintf("%s %s (%s)", ine, p.labels[ine], province))
		}
		slices.Sort(list)
		notes = append(notes, fmt.Sprintf("%q names %d municipalities: %s. Add a province or use the INE code to select one.", p.municipalityInput, len(list), strings.Join(list, ", ")))
	}
	return warnings, notes
}
