package sanidad

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLiveSanidadDirectories(t *testing.T) {
	if os.Getenv("SANIDAD_CENTROS_LIVE") != "1" {
		t.Skip("set SANIDAD_CENTROS_LIVE=1 to run live integration tests against sanidad.gob.es")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c := NewClient()

	t.Run("CNH 2024 hospitals and single hospital lookup", func(t *testing.T) {
		res, err := c.SearchHospitals(ctx, HospitalSearchFilter{CCAA: "15", Limit: 20})
		if err != nil {
			t.Fatalf("SearchHospitals live failed: %v", err)
		}
		if res.TotalInDataset != 848 {
			t.Fatalf("expected 848 hospitals in CNH 2024, got %d", res.TotalInDataset)
		}
		if res.Count == 0 {
			t.Fatal("expected Navarra hospitals > 0")
		}

		detail, err := c.GetHospital(ctx, "310121")
		if err != nil {
			t.Fatalf("GetHospital(310121) live failed: %v", err)
		}
		if !detail.Cached {
			t.Fatal("expected second CNH 2024 query to hit in-process ZIP cache")
		}
		if !strings.Contains(FoldSearch(detail.Hospital.Name), "garcia orcoyen") {
			t.Fatalf("unexpected hospital name for 310121: %q", detail.Hospital.Name)
		}
		if detail.Hospital.Beds == nil || *detail.Hospital.Beds != 108 {
			t.Fatalf("expected 108 beds for 310121, got %v", detail.Hospital.Beds)
		}
	})

	t.Run("SIAP AP 2026 primary care centers and health zones", func(t *testing.T) {
		ap, err := c.SearchPrimaryCare(ctx, PrimaryCareFilter{Municipality: "Chera", Limit: 10})
		if err != nil {
			t.Fatalf("SearchPrimaryCare live failed: %v", err)
		}
		if ap.TotalInDataset != 13053 {
			t.Fatalf("expected 13053 primary care centers in SIAP AP 2026, got %d", ap.TotalInDataset)
		}
		if ap.Count == 0 {
			t.Fatal("expected Chera primary care center")
		}

		zones, err := c.ListHealthZones(ctx, HealthZonesFilter{Province: "04", Limit: 10})
		if err != nil {
			t.Fatalf("ListHealthZones live failed: %v", err)
		}
		if !zones.Cached {
			t.Fatal("expected ListHealthZones to hit warm SIAP AP 2026 cache")
		}
		if zones.TotalInDataset != 2769 {
			t.Fatalf("expected 2769 basic health zones in SIAP AP 2026, got %d", zones.TotalInDataset)
		}
		if zones.Count == 0 {
			t.Fatal("expected Almeria health zones > 0")
		}
	})

	t.Run("DUE 2025 emergency care devices", func(t *testing.T) {
		due, err := c.SearchEmergencyCare(ctx, EmergencyDevicesFilter{Province: "04", Type: "SUAP", Limit: 10})
		if err != nil {
			t.Fatalf("SearchEmergencyCare live failed: %v", err)
		}
		if due.TotalInDataset != 2101 {
			t.Fatalf("expected 2101 emergency devices in DUE 2025, got %d", due.TotalInDataset)
		}
		if due.Count == 0 {
			t.Fatal("expected Almeria SUAP devices > 0")
		}
	})
}

func TestLivePlaceFilters(t *testing.T) {
	if os.Getenv("SANIDAD_CENTROS_LIVE") != "1" {
		t.Skip("set SANIDAD_CENTROS_LIVE=1 to run live integration tests against sanidad.gob.es")
	}
	c := NewClient()
	search := map[string]placeSearch{}
	for _, s := range placeSearches {
		search[s.name] = s
	}

	cases := []struct {
		command  string
		query    placeQuery
		total    int // 0 accepts any non-empty result
		province string
		code     string
	}{
		{"primary", placeQuery{province: "A Coruña"}, 160, "15", ""},
		{"primary", placeQuery{province: "Vizcaya"}, 0, "48", ""},
		{"hospitals", placeQuery{province: "Bizkaia"}, 0, "48", ""},
		{"zones", placeQuery{province: "La Rioja"}, 0, "26", ""},
		{"emergency", placeQuery{province: "Las Palmas"}, 0, "35", ""},
		{"primary", placeQuery{ccaa: "Comunidad de Madrid"}, 0, "28", ""},
		{"hospitals", placeQuery{ccaa: "Comunidad de Madrid"}, 0, "28", ""},
		{"primary", placeQuery{ccaa: "Catalunya"}, 0, "", ""},
		{"zones", placeQuery{ccaa: "Euskadi"}, 0, "", ""},
		{"primary", placeQuery{ccaa: "Ceuta"}, 3, "51", ""},
		{"primary", placeQuery{ccaa: "Melilla"}, 4, "52", ""},
		{"emergency", placeQuery{ccaa: "Ceuta"}, 1, "51", ""},
		{"emergency", placeQuery{ccaa: "Melilla"}, 1, "52", ""},
		{"primary", placeQuery{municipality: "Los Barrios"}, 4, "11", "110086"},
		{"primary", placeQuery{municipality: "El Ejido"}, 0, "04", "049026"},
		{"hospitals", placeQuery{municipality: "El Ejido"}, 0, "04", "049026"},
		{"hospitals", placeQuery{municipality: "L'Hospitalet de Llobregat"}, 0, "08", "081017"},
		{"hospitals", placeQuery{municipality: "28079"}, 0, "28", "280796"},
		{"primary", placeQuery{municipality: "10014"}, 0, "10", "100149"},
	}
	for _, tc := range cases {
		got, err := search[tc.command].run(c, tc.query)
		if err != nil || got.total == 0 || (tc.total > 0 && got.total != tc.total) {
			t.Errorf("%s %+v: total=%d err=%v, want %d", tc.command, tc.query, got.total, err, tc.total)
			continue
		}
		if tc.province != "" && !slices.Equal(uniqueSorted(got.provinces), []string{tc.province}) {
			t.Errorf("%s %+v: provinces=%v, want %s", tc.command, tc.query, got.provinces, tc.province)
		}
		if tc.code != "" && !slices.Equal(uniqueSorted(got.codes), []string{tc.code}) {
			t.Errorf("%s %+v: codes=%v, want %s", tc.command, tc.query, got.codes, tc.code)
		}
		t.Logf("%s %+v: total=%d", tc.command, tc.query, got.total)
	}
}

// Every label and code in the published files must be accepted back as a filter.
func TestLiveMunicipalityAliases(t *testing.T) {
	if os.Getenv("SANIDAD_CENTROS_LIVE") != "1" {
		t.Skip("set SANIDAD_CENTROS_LIVE=1 to run live integration tests against sanidad.gob.es")
	}
	c := NewClient()
	var parsed *parsedAP
	if _, _, err := c.fetchZipSnapshot(context.Background(), PathAP2026, "SIAP_AP_2026", func(raw []byte) (err error) {
		parsed, err = parseAP2026Zip(raw)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(parsed.munis) != 8131 {
		t.Errorf("got %d municipalities, want 8131", len(parsed.munis))
	}

	byCode := map[string]string{}
	byName := map[string][]string{}
	inverted := 0
	for _, m := range parsed.munis {
		byCode[m.ine] = m.name
		for _, n := range placeNames(m.name) {
			byName[n] = append(byName[n], m.ine)
		}
		if head, tail, ok := strings.Cut(m.name, ","); ok {
			inverted++
			if placeArticles[foldPlace(tail)] && !slices.Contains(byName[foldPlace(tail+" "+head)], m.ine) {
				t.Errorf("%q is not found by its natural name", m.name)
			}
		}
	}
	if inverted != 608 {
		t.Errorf("got %d inverted names, want 608", inverted)
	}
	for alias, ine := range municipalityAliases {
		if byCode[ine] == "" {
			t.Errorf("alias %q points to unknown INE code %s", alias, ine)
		}
		if alias != "castello" && len(byName[alias]) > 0 {
			t.Errorf("alias %q hides the official name of %v", alias, byName[alias])
		}
	}
	for _, center := range parsed.centers {
		if _, isCode, err := parseMunicipalityCode(center.MunicipalityCode); !isCode || err != nil {
			t.Fatalf("published code %q rejected: %v", center.MunicipalityCode, err)
		}
		if got, err := ccaaIndex.resolve("ccaa", center.CCAA, 19); err != nil || (got != center.CCAACode && got != ingesaGrouped) {
			t.Fatalf("published CCAA %q resolves to %q: %v", center.CCAA, got, err)
		}
		if got, err := provinceIndex.resolve("province", center.Province, 52); err != nil || got != center.ProvinceCode {
			t.Fatalf("published province %q resolves to %q: %v", center.Province, got, err)
		}
	}
	res, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range res.Hospitals {
		if got, err := ccaaIndex.resolve("ccaa", h.CCAA, 19); err != nil || got != h.CCAACode {
			t.Fatalf("published CCAA %q resolves to %q: %v", h.CCAA, got, err)
		}
		if got, err := provinceIndex.resolve("province", h.Province, 52); err != nil || got != h.ProvinceCode {
			t.Fatalf("published province %q resolves to %q: %v", h.Province, got, err)
		}
	}
}
