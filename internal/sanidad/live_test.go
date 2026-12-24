package sanidad

import (
	"context"
	"os"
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
