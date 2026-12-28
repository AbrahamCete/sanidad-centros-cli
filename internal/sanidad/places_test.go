package sanidad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

type fixturePlace struct {
	code, name string
}

// Real codes and labels from the Ministry's CH_MUNICIPIOS.txt.
var fixturePlaces = []fixturePlace{
	{"010014", "Alegría-Dulantzi"}, {"010590", "Vitoria-Gasteiz"}, {"030149", "Alicante/Alacant"},
	{"030422", "Benitachell/Poble Nou de Benitatxell, el"}, {"030651", "Elche/Elx"}, {"039016", "Poblets, els"},
	{"049026", "Ejido, El"}, {"070440", "Pobla, Sa"}, {"070598", "Salines, Ses"}, {"080863", "Franqueses del Vallès, Les"},
	{"081017", "Hospitalet de Llobregat, L'"}, {"100149", "Aldeanueva de la Vera"}, {"110086", "Barrios, Los"},
	{"120402", "Castelló de la Plana"}, {"121359", "Vila-real"}, {"150308", "Coruña, A"},
	{"150709", "Pontes de García Rodríguez, As"}, {"161356", "Moya"}, {"170792", "Girona"},
	{"200697", "Donostia/San Sebastián"}, {"241152", "Ponferrada"}, {"260892", "Logroño"}, {"280796", "Madrid"},
	{"290672", "Málaga"}, {"290944", "Vélez-Málaga"}, {"312016", "Pamplona/Iruña"}, {"320126", "Blancos, Os"},
	{"320198", "Carballiño, O"}, {"350136", "Moya"}, {"350167", "Palmas de Gran Canaria, Las"},
	{"380239", "San Cristóbal de La Laguna"}, {"462508", "València"}, {"462573", "Castelló"}, {"480209", "Bilbao"},
	{"510013", "Ceuta"}, {"520018", "Melilla"},
}

const fixtureEmptyMunicipality = "040010" // Abla: listed in the lookup, without any center.

// Province rows: INE code, CNH spelling, SIAP spelling, CNH CCAA code. SIAP files Ceuta and Melilla under 18.
var fixtureProvinces = []struct{ code, cnh, siap, ccaa string }{
	{"01", "Álava", "ARABA/ÁLAVA", "16"}, {"03", "Alicante", "ALICANTE/ALACANT", "10"}, {"04", "Almería", "ALMERÍA", "01"},
	{"07", "Illes Balears", "BALEARS, ILLES", "04"}, {"08", "Barcelona", "BARCELONA", "09"}, {"10", "Cáceres", "CÁCERES", "11"},
	{"11", "Cádiz", "CÁDIZ", "01"}, {"12", "Castellón", "CASTELLÓN/CASTELLÓ", "10"}, {"15", "A Coruña", "CORUÑA, A", "12"},
	{"16", "Cuenca", "CUENCA", "08"}, {"17", "Girona", "GIRONA", "09"}, {"20", "Guipúzcoa", "GIPUZKOA", "16"},
	{"24", "León", "LEÓN", "07"}, {"26", "La Rioja", "RIOJA, LA", "17"}, {"28", "Madrid", "MADRID", "13"},
	{"29", "Malaga", "MÁLAGA", "01"}, {"31", "Navarra", "NAVARRA", "15"}, {"32", "Ourense", "OURENSE", "12"},
	{"35", "Las Palmas", "PALMAS, LAS", "05"}, {"38", "Santa Cruz De Tenerife", "SANTA CRUZ DE TENERIFE", "05"},
	{"46", "Valencia", "VALENCIA/VALÈNCIA", "10"}, {"48", "Vizcaya", "BIZKAIA", "16"}, {"51", "Ceuta", "CEUTA", "18"},
	{"52", "Melilla", "MELILLA", "19"},
}

var fixtureCCAA = map[string][2]string{
	"01": {"Andalucía", "ANDALUCÍA"}, "04": {"Illes Balears", "BALEARES (ISLAS)"}, "05": {"Canarias", "CANARIAS"},
	"07": {"Castilla y León", "CASTILLA Y LEÓN"}, "08": {"Castilla-La Mancha", "CASTILLA-LA MANCHA"},
	"09": {"Cataluña", "CATALUÑA"}, "10": {"Comunidad Valenciana", "COMUNIDAD VALENCIANA"}, "11": {"Extremadura", "EXTREMADURA"},
	"12": {"Galicia", "GALICIA"}, "13": {"Madrid", "MADRID (COMUNIDAD DE)"}, "15": {"C. Foral de Navarra", "NAVARRA (COMUNIDAD FORAL DE)"},
	"16": {"País Vasco", "PAÍS VASCO"}, "17": {"La Rioja", "LA RIOJA"}, "18": {"Ceuta", "CEUTA y MELILLA (INGESA)"},
	"19": {"Melilla", ""},
}

// newPlacesClient serves one hospital, center, zone, and device per fixture place, using
// the spellings and code padding of each official file.
func newPlacesClient(t *testing.T) (*Client, *atomic.Int32) {
	t.Helper()
	prov := map[string]int{}
	var ccaa, provs, munis, areas, zones, centers, devices, hospitals strings.Builder
	for code, n := range fixtureCCAA {
		if n[1] != "" {
			fmt.Fprintf(&ccaa, "%s;%q\r\n", strings.TrimLeft(code, "0"), n[1])
		}
	}
	for i, p := range fixtureProvinces {
		prov[p.code] = i
		siapCCAA := strings.TrimLeft(p.ccaa, "0")
		if siapCCAA == "19" {
			siapCCAA = "18"
		}
		fmt.Fprintf(&provs, "%s;%q;%s\r\n", strings.TrimLeft(p.code, "0"), p.siap, siapCCAA)
		fmt.Fprintf(&areas, "A%s;\"AREA %s\";%s;%s\r\n", p.code, p.code, siapCCAA, strings.TrimLeft(p.code, "0"))
		fmt.Fprintf(&zones, "Z%s;A%s;\"ZONE %s\"\r\n", p.code, p.code, p.code)
	}
	hospitals.WriteString("CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail\r\n")
	addMuni := func(code, name string) {
		fmt.Fprintf(&munis, "%q;%q;%q\r\n", strings.TrimLeft(code, "0"), strings.TrimLeft(code[:2], "0"), name)
	}
	addCenter := func(id, code, locality string) {
		fmt.Fprintf(&centers, "%s;A%s;Z%s;1;\"CENTER %s\";1;\"STREET\";%q;\"1\";\"N\";%q;\"1\";\"X\";\"1\"\r\n",
			id, code[:2], code[:2], id, locality, strings.TrimLeft(code, "0"))
		fmt.Fprintf(&devices, "%q;\"PAC\";\"DEVICE %s\";\"1\";%q;\"1\";\"PAC\";\"24h\";%q;\"PAC\";\"STREET\"\r\n",
			id, id, locality, strings.TrimLeft(code, "0"))
	}
	for i, m := range fixturePlaces {
		p := fixtureProvinces[prov[m.code[:2]]]
		addMuni(m.code, m.name)
		addCenter(fmt.Sprint(1000+i), m.code, strings.ToUpper(m.name))
		fmt.Fprintf(&hospitals, "1\t%d\tHospital %d\tStreet\t1\t%s\t%s\t%s\t%s\t%s\t%s\t1\t10\tC11\tGenerales\t2\tPublic\tN\t\t\tN\t\r\n",
			1000+i, i, m.code, m.name, p.code, p.cnh, p.ccaa, fixtureCCAA[p.ccaa][0])
	}
	addMuni(fixtureEmptyMunicipality, "Abla")
	addCenter("2000", "110086", "PALMONES")
	addCenter("2001", "241152", "SALAS DE LOS BARRIOS")
	addCenter("2002", "110086", "BARRIOS (LOS)")

	cnhZip := buildTestZip(t, map[string][]byte{"DIRECTORIO DE CENTROS.txt": encodeLatin1(hospitals.String())})
	geo := map[string][]byte{
		"SIAP_CCAA.txt": encodeLatin1(ccaa.String()), "SIAP_PROVINCIAS.txt": encodeLatin1(provs.String()),
		"CH_MUNICIPIOS.txt": encodeLatin1(munis.String()),
	}
	ap := map[string][]byte{
		"SIAP_AREASALUD_CD.txt": encodeLatin1(areas.String()), "SIAP_ZONABASICA.txt": encodeLatin1(zones.String()),
		"SIAP_CENTROS.txt": encodeLatin1(centers.String()),
	}
	due := map[string][]byte{"SIAP_DISP_EXTRAS.txt": encodeLatin1(devices.String())}
	for name, raw := range geo {
		ap[name], due[name] = raw, raw
	}
	bodies := map[string][]byte{PathCNH2024: cnhZip, PathAP2026: buildTestZip(t, ap), PathDUE2025: buildTestZip(t, due)}

	hits := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if body, ok := bodies[r.URL.Path]; ok {
			_, _ = w.Write(body)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(WithBaseURL(srv.URL), WithRetryDelay(0)), hits
}

type placeAnswer struct {
	codes, provinces []string
	total            int
	warnings, notes  string
}

type placeQuery struct{ ccaa, province, municipality string }

type placeSearch struct {
	name    string
	isSIAP  bool
	hasMuni bool
	run     func(*Client, placeQuery) (placeAnswer, error)
}

func uniqueSorted(in []string) []string {
	slices.Sort(in)
	return slices.Compact(in)
}

var placeSearches = []placeSearch{
	{"hospitals", false, true, func(c *Client, q placeQuery) (placeAnswer, error) {
		r, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{CCAA: q.ccaa, Province: q.province, Municipality: q.municipality})
		if err != nil {
			return placeAnswer{}, err
		}
		a := placeAnswer{total: r.TotalMatching, warnings: strings.Join(r.Warnings, "|"), notes: strings.Join(r.Notes, "|")}
		for _, h := range r.Hospitals {
			a.codes, a.provinces = append(a.codes, h.MunicipalityCode), append(a.provinces, h.ProvinceCode)
		}
		return a, nil
	}},
	{"primary", true, true, func(c *Client, q placeQuery) (placeAnswer, error) {
		r, err := c.SearchPrimaryCare(context.Background(), PrimaryCareFilter{CCAA: q.ccaa, Province: q.province, Municipality: q.municipality})
		if err != nil {
			return placeAnswer{}, err
		}
		a := placeAnswer{total: r.TotalMatching, warnings: strings.Join(r.Warnings, "|"), notes: strings.Join(r.Notes, "|")}
		for _, h := range r.Centers {
			a.codes, a.provinces = append(a.codes, h.MunicipalityCode), append(a.provinces, h.ProvinceCode)
		}
		return a, nil
	}},
	{"emergency", true, true, func(c *Client, q placeQuery) (placeAnswer, error) {
		r, err := c.SearchEmergencyCare(context.Background(), EmergencyDevicesFilter{CCAA: q.ccaa, Province: q.province, Municipality: q.municipality})
		if err != nil {
			return placeAnswer{}, err
		}
		a := placeAnswer{total: r.TotalMatching, warnings: strings.Join(r.Warnings, "|"), notes: strings.Join(r.Notes, "|")}
		for _, h := range r.Devices {
			a.codes, a.provinces = append(a.codes, h.MunicipalityCode), append(a.provinces, h.ProvinceCode)
		}
		return a, nil
	}},
	{"zones", true, false, func(c *Client, q placeQuery) (placeAnswer, error) {
		r, err := c.ListHealthZones(context.Background(), HealthZonesFilter{CCAA: q.ccaa, Province: q.province})
		if err != nil {
			return placeAnswer{}, err
		}
		a := placeAnswer{total: r.TotalMatching, warnings: strings.Join(r.Warnings, "|"), notes: strings.Join(r.Notes, "|")}
		for _, h := range r.Zones {
			a.provinces = append(a.provinces, h.ProvinceCode)
		}
		return a, nil
	}},
}

func TestProvinceFilterSpellings(t *testing.T) {
	c, _ := newPlacesClient(t)
	cases := map[string][]string{
		"01": {"Araba/Álava", "Álava", "alava", "Araba", "1", "01"},
		"03": {"Alicante", "Alacant"},
		"07": {"Illes Balears", "Balears, Illes", "Baleares", "Islas Baleares"},
		"12": {"Castellón", "Castelló"},
		"15": {"A Coruña", "CORUÑA, A", "La Coruña", "Coruña", "A Corun\u0303a"},
		"17": {"Girona", "Gerona"},
		"20": {"Gipuzkoa", "Guipúzcoa"},
		"26": {"La Rioja", "RIOJA, LA", "Rioja"},
		"28": {"Madrid", "Comunidad de Madrid"},
		"29": {"Málaga", "malaga"},
		"32": {"Ourense", "Orense"},
		"35": {"Las Palmas", "PALMAS, LAS"},
		"38": {"Santa Cruz de Tenerife", "Tenerife"},
		"46": {"Valencia", "València"},
		"48": {"Bizkaia", "Vizcaya", "48"},
	}
	for _, s := range placeSearches {
		for want, spellings := range cases {
			for _, in := range spellings {
				got, err := s.run(c, placeQuery{province: in})
				if err != nil || got.total == 0 || !slices.Equal(uniqueSorted(got.provinces), []string{want}) {
					t.Errorf("%s province %q: provinces=%v err=%v, want %s", s.name, in, got.provinces, err, want)
				}
			}
		}
	}
}

func TestCCAAFilterSpellings(t *testing.T) {
	c, _ := newPlacesClient(t)
	cases := map[string][]string{
		"28":       {"Comunidad de Madrid", "Madrid", "MADRID (COMUNIDAD DE)", "13"},
		"08 17":    {"Cataluña", "Catalunya", "9"},
		"01 20 48": {"Euskadi", "País Vasco"},
		"03 12 46": {"Comunidad Valenciana", "Comunitat Valenciana", "Valencia"},
		"07":       {"Illes Balears", "Baleares", "BALEARES (ISLAS)"},
		"26":       {"La Rioja", "Rioja, La"},
		"31":       {"Navarra", "C. Foral de Navarra", "NAVARRA (COMUNIDAD FORAL DE)", "Comunidad Foral de Navarra"},
		"10":       {"Extremadura"},
		"04 11 29": {"Andalucía"},
		"24":       {"Castilla y León", "Castilla-León"},
		"51 52":    {"Ceuta y Melilla", "CEUTA y MELILLA (INGESA)"},
		"51":       {"Ceuta"},
		"52":       {"Melilla", "19"},
	}
	for _, s := range placeSearches {
		for want, spellings := range cases {
			for _, in := range spellings {
				got, err := s.run(c, placeQuery{ccaa: in})
				if err != nil || strings.Join(uniqueSorted(got.provinces), " ") != want {
					t.Errorf("%s ccaa %q: provinces=%v err=%v, want %s", s.name, in, got.provinces, err, want)
				}
			}
		}
	}
}

func TestMunicipalityFilterSpellings(t *testing.T) {
	c, _ := newPlacesClient(t)
	cases := map[string][]string{
		"010590":        {"Vitoria", "Gasteiz", "Vitoria-Gasteiz"},
		"030149":        {"Alicante", "Alacant", "Alacant/Alicante"},
		"030422":        {"Benitachell", "El Poble Nou de Benitatxell"},
		"030651":        {"Elche", "Elx"},
		"039016":        {"Els Poblets"},
		"049026":        {"El Ejido", "Ejido, El", "Ejido", "ejido (el)"},
		"070440":        {"Sa Pobla"},
		"070598":        {"Ses Salines"},
		"080863":        {"Les Franqueses", "Les Franqueses del Vallès"},
		"081017":        {"L'Hospitalet de Llobregat", "L’Hospitalet de Llobregat", "Hospitalet de Llobregat"},
		"110086":        {"Los Barrios"},
		"120402":        {"Castellón", "Castellón de la Plana"},
		"120402 462573": {"Castelló"},
		"121359":        {"Villarreal", "Vila-real"},
		"150308":        {"A Coruña", "La Coruña", "Coruña, A"},
		"150709":        {"As Pontes", "As Pontes de García Rodríguez"},
		"161356 350136": {"Moya"},
		"170792":        {"Gerona"},
		"200697":        {"Donostia", "San Sebastián", "Donostia-San Sebastián"},
		"290672":        {"Málaga", "Ma\u0301laga"},
		"312016":        {"Pamplona", "Iruña"},
		"320126":        {"Os Blancos"},
		"320198":        {"O Carballiño"},
		"350167":        {"Las Palmas de Gran Canaria", "Las Palmas"},
		"380239":        {"La Laguna", "San Cristóbal de La Laguna"},
		"462508":        {"València", "Valencia"},
	}
	for _, s := range placeSearches {
		if !s.hasMuni {
			continue
		}
		for want, spellings := range cases {
			for _, in := range spellings {
				got, err := s.run(c, placeQuery{municipality: in})
				if err != nil || strings.Join(uniqueSorted(got.codes), " ") != want {
					t.Errorf("%s municipality %q: codes=%v err=%v, want %s", s.name, in, got.codes, err, want)
				}
				if ambiguous := strings.Contains(want, " "); ambiguous != strings.Contains(got.notes, "municipalities") {
					t.Errorf("%s municipality %q: ambiguity note=%q", s.name, in, got.notes)
				}
			}
		}
		got, err := s.run(c, placeQuery{municipality: "Moya", province: "Cuenca"})
		if err != nil || !slices.Equal(got.codes, []string{"161356"}) || got.notes != "" {
			t.Errorf("%s Moya in Cuenca: %+v err=%v", s.name, got, err)
		}
	}
}

func TestUnknownPlaces(t *testing.T) {
	c, hits := newPlacesClient(t)
	bad := []placeQuery{
		{province: "Atlantis"}, {province: "53"}, {province: "0"}, {province: "015"}, {province: "Cataluña"},
		{ccaa: "Atlantis"}, {ccaa: "20"}, {ccaa: "Barcelona"}, {ccaa: "Castilla"},
	}
	badMuni := []placeQuery{
		{municipality: "2807"}, {municipality: "2807961"}, {municipality: "280790"}, {municipality: "99001"},
		{municipality: "28079A"}, {municipality: "00079"},
	}
	for _, s := range placeSearches {
		queries := bad
		if s.hasMuni {
			queries = append(slices.Clone(bad), badMuni...)
		}
		for _, q := range queries {
			if _, err := s.run(c, q); !errors.As(err, new(*ValidationError)) {
				t.Errorf("%s %+v: err=%v, want ValidationError", s.name, q, err)
			}
		}
	}
	if hits.Load() != 0 {
		t.Errorf("place validation made %d upstream requests, want 0", hits.Load())
	}

	for _, s := range placeSearches {
		if !s.hasMuni {
			continue
		}
		for _, in := range []string{"Atlantis", "Barrio", "28001", "de la"} {
			got, err := s.run(c, placeQuery{municipality: in})
			if s.isSIAP {
				if !errors.As(err, new(*ValidationError)) {
					t.Errorf("%s municipality %q: %+v err=%v, want ValidationError", s.name, in, got, err)
				}
			} else if err != nil || got.total != 0 || !strings.Contains(got.warnings, "no hospital") {
				t.Errorf("%s municipality %q: %+v err=%v, want a warning", s.name, in, got, err)
			}
		}
	}
}

func TestEmptyPlaceResultsAlwaysWarn(t *testing.T) {
	c, _ := newPlacesClient(t)
	for _, s := range placeSearches {
		queries := []placeQuery{{ccaa: "Galicia", province: "Madrid"}, {province: "Soria"}}
		if s.hasMuni {
			queries = append(queries, placeQuery{province: "Cádiz", municipality: "Madrid"}, placeQuery{municipality: "Abla"})
		}
		for _, q := range queries {
			got, err := s.run(c, q)
			if err != nil || got.total != 0 || got.warnings == "" {
				t.Errorf("%s %+v: %+v err=%v, want an empty result with a warning", s.name, q, got, err)
			}
		}
	}
}

func TestMunicipalityNeverMatchesInsideAnotherName(t *testing.T) {
	c, _ := newPlacesClient(t)
	r, err := c.SearchPrimaryCare(context.Background(), PrimaryCareFilter{Municipality: "Los Barrios"})
	if err != nil {
		t.Fatal(err)
	}
	if r.TotalMatching != 3 {
		t.Fatalf("got %d centers, want 3", r.TotalMatching)
	}
	for _, center := range r.Centers {
		if center.MunicipalityCode != "110086" {
			t.Errorf("wrong place: %+v", center)
		}
	}

	// A locality that is not a municipality still works, by its full name and with a warning.
	r, err = c.SearchPrimaryCare(context.Background(), PrimaryCareFilter{Municipality: "Salas de los Barrios"})
	if err != nil || r.TotalMatching != 1 || r.Centers[0].CenterID != "2001" || !strings.Contains(strings.Join(r.Warnings, "|"), "locality") {
		t.Fatalf("locality fallback: %+v err=%v", r, err)
	}
}

func TestCeutaAndMelillaNotes(t *testing.T) {
	c, _ := newPlacesClient(t)
	for _, s := range placeSearches {
		for _, in := range []string{"Ceuta", "Melilla", "18", "19"} {
			got, err := s.run(c, placeQuery{ccaa: in})
			if err != nil {
				t.Fatal(err)
			}
			if hasNote := strings.Contains(got.notes, "group Ceuta and Melilla"); hasNote != s.isSIAP {
				t.Errorf("%s ccaa %q: notes=%q", s.name, in, got.notes)
			}
			if in == "18" && s.isSIAP && !slices.Equal(uniqueSorted(got.provinces), []string{"51", "52"}) {
				t.Errorf("%s ccaa 18: provinces=%v, want both", s.name, got.provinces)
			}
		}
	}
}

func TestMunicipalityCodes(t *testing.T) {
	c, _ := newPlacesClient(t)
	cases := map[string]string{
		"28079": "280796", "280796": "280796", "10014": "100149", "100149": "100149",
		"01001": "010014", "010014": "010014", " 28079 ": "280796",
	}
	for _, s := range placeSearches {
		if !s.hasMuni {
			continue
		}
		for in, want := range cases {
			got, err := s.run(c, placeQuery{municipality: in})
			if err != nil || !slices.Equal(got.codes, []string{want}) {
				t.Errorf("%s municipality %q: codes=%v err=%v, want %s", s.name, in, got.codes, err, want)
			}
		}
	}
	r, err := c.SearchPrimaryCare(context.Background(), PrimaryCareFilter{Municipality: "010014"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r.Centers)
	if !strings.Contains(string(raw), `"municipality_code":"010014","municipality_ine_code":"01001"`) {
		t.Errorf("codes are not padded: %s", raw)
	}
}

func TestUnmatchedFunctionalStructureRows(t *testing.T) {
	files, err := extractZipMembers(sampleCNHZip(t), map[string]bool{"DIRECTORIO DE CENTROS.txt": true, "ESTRUCTURA FUNCIONAL.txt": true})
	if err != nil {
		t.Fatal(err)
	}
	complexRow := "\t140285\tComplejo Pedroches\t14\tCórdoba\t01\tAndalucía\tN\t01\tSin concierto\tN\t\t\tS\t\t1\t1\t0\t0\t0\t0\t0\t0\t0\t0\t2\t2\t12\r\n"
	files["ESTRUCTURA FUNCIONAL.txt"] = append(files["ESTRUCTURA FUNCIONAL.txt"], encodeLatin1(complexRow)...)
	body := buildTestZip(t, files)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	defer srv.Close()
	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))

	inComplex, err := c.GetHospital(context.Background(), "140121")
	if err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(inComplex.Warnings, "|")
	if !strings.Contains(warnings, "unmatched_functional_structure_rows: 1") || !strings.Contains(warnings, "140285") {
		t.Errorf("warnings=%q", warnings)
	}
	standalone, err := c.GetHospital(context.Background(), "310121")
	if err != nil || strings.Contains(strings.Join(standalone.Warnings, "|"), "unmatched_functional_structure_rows") {
		t.Errorf("standalone hospital: err=%v warnings=%v", err, standalone.Warnings)
	}
}

func TestDatasetsMarkReferenceOnlyMetadata(t *testing.T) {
	raw, err := json.Marshal(NewClient().ListDatasets())
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Datasets []struct {
			ID            string `json:"id"`
			Description   string `json:"description"`
			ReferenceOnly bool   `json:"reference_only"`
		} `json:"datasets"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	for _, d := range res.Datasets {
		want := d.ID == "cnh_metadata_2024"
		if d.ReferenceOnly != want || strings.Contains(d.Description, "not queried by any command") != want {
			t.Errorf("dataset %+v: want reference_only=%v", d, want)
		}
	}
}
