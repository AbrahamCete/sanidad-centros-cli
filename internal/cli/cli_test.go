package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AbrahamCete/sanidad-centros-cli/internal/sanidad"
)

func buildCLITestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		raw := make([]byte, 0, len(content))
		for _, r := range content {
			if r <= 0xFF {
				raw = append(raw, byte(r))
			} else {
				raw = append(raw, '?')
			}
		}
		if _, err := w.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func startMockSanidadServer(t *testing.T) *httptest.Server {
	t.Helper()
	cnhZip := buildCLITestZip(t, map[string]string{
		"DIRECTORIO DE CENTROS.txt": strings.Join([]string{
			"CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail",
			"1531000730\t310121\tHospital \x1b[31mGarcía\x1b[0m Orcoyen\tCalle Santa Soria 22\t848435000\t310977\tEstella-Lizarra\t31\tNavarra\t15\tC. Foral de Navarra\t31200\t108\tC11\tHospitales Generales\t2\tServicios Autonómicos\tN\t\t\tN\tgerencia@navarra.es",
		}, "\r\n") + "\r\n",
	})
	apZip := buildCLITestZip(t, map[string]string{
		"SIAP_CCAA.txt":          "10;\"COMUNIDAD VALENCIANA\"\r\n",
		"SIAP_PROVINCIAS.txt":    "46;\"VALENCIA/VALÈNCIA\";10\r\n",
		"CH_MUNICIPIOS.txt":      "\"461081\";\"46\";\"Chera\"\r\n",
		"SIAP_AREASALUD_CD.txt":  "8613;\"DEPARTAMENTO REQUENA\";10;46\r\n",
		"SIAP_ZONABASICA.txt":    "21990;8613;\"REQUENA\"\r\n",
		"SIAP_TIPOCENTRO.txt":    "1;\"CENTRO SALUD\"\r\n2;\"CONSULTORIO LOCAL\"\r\n",
		"SIAP_MOD_GESTIONES.txt": "\"1\";\"Pública Directa\"\r\n",
		"SIAP_CENTROS.txt":       `114744;8613;21990;2;"CHERA";1046000375;"CALLE ANTONIO SÁNCHEZ PLÁ, Nº 5";"CHERA";"962332200";"N";"461081";"46350";"AGÈNCIA VALENCIANA DE SALUT";"1"` + "\r\n",
	})
	dueZip := buildCLITestZip(t, map[string]string{
		"SIAP_CCAA.txt":        "1;\"ANDALUCÍA\"\r\n",
		"SIAP_PROVINCIAS.txt":  "4;\"ALMERÍA\";1\r\n",
		"CH_MUNICIPIOS.txt":    "\"40010\";\"4\";\"Abla\"\r\n",
		"SIAP_DISP_EXTRAS.txt": `"2261";"SERVICIO DE URGENCIA (SUAP)";"CENTRO SALUD ABLA";"04510";"ABLA";"697956216";"SUAP";"24 horas.";"40010";"SUAP";"CALLE SANTOS MÁRTIRES, Nº 22"` + "\r\n",
	})

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case sanidad.PathCNH2024:
			_, _ = w.Write(cnhZip)
		case sanidad.PathAP2026:
			_, _ = w.Write(apZip)
		case sanidad.PathDUE2025:
			_, _ = w.Write(dueZip)
		default:
			http.NotFound(w, r)
		}
	}))
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestCLICommandsJSONAndHuman(t *testing.T) {
	srv := startMockSanidadServer(t)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		app := &App{Version: "1.2.3", Client: client, Stdout: &stdout, Stderr: &stderr}
		code := app.Run(context.Background(), args)
		return code, stdout.String(), stderr.String()
	}

	t.Run("version JSON and human", func(t *testing.T) {
		code, out, _ := run("version")
		if code != ExitOK {
			t.Fatalf("code=%d", code)
		}
		var m map[string]string
		if err := json.Unmarshal([]byte(out), &m); err != nil || m["version"] != "1.2.3" {
			t.Fatalf("unexpected version JSON: %q (err=%v)", out, err)
		}
		code, out, _ = run("version", "--human")
		if code != ExitOK || !strings.Contains(out, "sanidad-centros 1.2.3") {
			t.Fatalf("unexpected version human: code=%d out=%q", code, out)
		}
	})

	t.Run("datasets local metadata", func(t *testing.T) {
		code, out, _ := run("datasets")
		if code != ExitOK || !strings.Contains(out, `"cnh_2024"`) || !strings.Contains(out, `"siap_ap_2026"`) || !strings.Contains(out, `"due_2025"`) {
			t.Fatalf("unexpected datasets output: code=%d out=%q", code, out)
		}
		code, out, _ = run("datasets", "--human")
		if code != ExitOK || !strings.Contains(out, "Source:") || !strings.Contains(out, "SANIDAD_CENTROS_BASE_URL") {
			t.Fatalf("expected Source and loopback notice in human datasets output, got code=%d out=%q", code, out)
		}
	})

	t.Run("hospitals JSON and sanitized human with Source and loopback notice", func(t *testing.T) {
		code, out, _ := run("hospitals", "--ccaa", "15")
		if code != ExitOK || !strings.Contains(out, `"310121"`) {
			t.Fatalf("hospitals JSON failed: code=%d out=%q", code, out)
		}
		code, out, _ = run("hospitals", "--human")
		if code != ExitOK {
			t.Fatalf("hospitals human failed: code=%d", code)
		}
		if strings.Contains(out, "\x1b[31m") {
			t.Fatalf("ANSI escape leaked into --human output: %q", out)
		}
		if !strings.Contains(out, "Source:") || !strings.Contains(out, "SANIDAD_CENTROS_BASE_URL") {
			t.Fatalf("missing Source footer or loopback notice: %q", out)
		}
	})

	t.Run("hospital detail found and not found", func(t *testing.T) {
		code, out, _ := run("hospital", "--", "310121")
		if code != ExitOK || !strings.Contains(out, `"310121"`) {
			t.Fatalf("hospital detail failed: code=%d out=%q", code, out)
		}
		code, out, _ = run("hospital", "310121", "--human")
		if code != ExitOK || !strings.Contains(out, "Beds: 108") {
			t.Fatalf("hospital detail human failed: code=%d out=%q", code, out)
		}
		code, _, errOut := run("hospital", "999999")
		if code != ExitNotFound || !strings.Contains(errOut, `"not_found"`) {
			t.Fatalf("expected exit 3 not_found, got code=%d stderr=%q", code, errOut)
		}
	})

	t.Run("primary, zones, and emergency commands", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"primary", "--ccaa", "10"}, `"114744"`},
			{[]string{"primary", "--human"}, "CHERA"},
			{[]string{"zones", "--province", "46"}, `"21990"`},
			{[]string{"zones", "--human"}, "REQUENA"},
			{[]string{"emergency", "--type", "SUAP"}, `"2261"`},
			{[]string{"emergency", "--human"}, "ABLA"},
		} {
			code, out, errOut := run(tc.args...)
			if code != ExitOK || !strings.Contains(out, tc.want) {
				t.Fatalf("args=%v failed: code=%d out=%q err=%q", tc.args, code, out, errOut)
			}
		}
	})

	t.Run("strict validation errors exit 2", func(t *testing.T) {
		badCases := [][]string{
			{"unknown"},
			{"help", "nonexistent"},
			{"help", "hospitals", "extra"},
			{"hospitals", "--limit", "10", "--limit", "20"},
			{"primary", "--teaching", "--teaching"},
			{"hospitals", "--query", "   "},
			{"hospitals", "--query", "---"},
			{"hospitals", "--query", "•••"},
			{"hospitals", "--limit", "-5"},
			{"hospitals", "--human=maybe"},
			{"hospitals", "--bogus", "1"},
			{"hospitals", "extra-pos"},
			{"hospital"},
			{"hospital", "abc"},
			{"primary", "--query", "bad\u202etext"},
			{"mcp", "--unknown"},
			{"hospitals", "--province", "Atlantis"},
			{"hospitals", "--municipality", "2807"},
			{"primary", "--ccaa", "Atlantis"},
			{"primary", "--municipality", "Atlantis"},
			{"zones", "--province", "53"},
			{"emergency", "--municipality", "Atlantis"},
		}
		for _, args := range badCases {
			code, _, errOut := run(args...)
			if code != ExitValidation {
				t.Fatalf("args=%v: expected exit 2, got %d (stderr=%q)", args, code, errOut)
			}
			if !strings.Contains(errOut, `"validation_error"`) {
				t.Fatalf("args=%v: expected validation_error envelope, got %q", args, errOut)
			}
		}
		// Repeated bool flags are rejected even when --human switches error rendering to text.
		for _, args := range [][]string{
			{"hospitals", "--human", "--human"},
			{"hospitals", "--human=true", "--human=false"},
		} {
			code, _, errOut := run(args...)
			if code != ExitValidation {
				t.Fatalf("args=%v: expected exit 2, got %d (stderr=%q)", args, code, errOut)
			}
			if !strings.Contains(errOut, "must not be repeated") {
				t.Fatalf("args=%v: expected repeat rejection message, got %q", args, errOut)
			}
		}
	})

	t.Run("empty place result carries a warning in JSON and human output", func(t *testing.T) {
		code, out, _ := run("hospitals", "--municipality", "Atlantis")
		if code != ExitOK || !strings.Contains(out, `"warnings"`) || !strings.Contains(out, "Atlantis") {
			t.Fatalf("code=%d out=%q", code, out)
		}
		code, out, _ = run("hospitals", "--municipality", "Atlantis", "--human")
		if code != ExitOK || !strings.Contains(out, "Atlantis") {
			t.Fatalf("code=%d out=%q", code, out)
		}
	})

	t.Run("datasets human output marks reference-only files", func(t *testing.T) {
		code, out, _ := run("datasets", "--human")
		if code != ExitOK || strings.Count(out, "Reference only") != 1 {
			t.Fatalf("code=%d out=%q", code, out)
		}
	})

	t.Run("stdout write failure returns exit 1 with stderr error", func(t *testing.T) {
		var stderr bytes.Buffer
		app := &App{Version: "1.0.0", Client: client, Stdout: failingWriter{}, Stderr: &stderr}
		code := app.Run(context.Background(), []string{"version"})
		if code != ExitUpstream || !strings.Contains(stderr.String(), `"error"`) {
			t.Fatalf("expected exit 1 with error envelope, got code=%d stderr=%q", code, stderr.String())
		}
	})
}

func TestCLIC1AndBiDiWireEscaping(t *testing.T) {
	cnhZip := buildCLITestZip(t, map[string]string{
		"DIRECTORIO DE CENTROS.txt": strings.Join([]string{
			"CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail",
			"1531000730\t310121\tHospital \u0085\u009b Orcoyen\tCalle 1\t848435000\t310977\tEstella\t31\tNavarra\t15\tNavarra\t31200\t108\tC11\tHospitales Generales\t2\tServicios Autonómicos\tN\t\t\tN\tx@example.es",
		}, "\r\n") + "\r\n",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == sanidad.PathCNH2024 {
			_, _ = w.Write(cnhZip)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		app := &App{Version: "1.2.3", Client: client, Stdout: &stdout, Stderr: &stderr}
		code := app.Run(context.Background(), args)
		return code, stdout.String(), stderr.String()
	}

	t.Run("JSON wire escapes C1 controls as valid JSON", func(t *testing.T) {
		code, out, errOut := run("hospitals", "--ccaa", "15")
		if code != ExitOK {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if strings.ContainsRune(out, '\u0085') || strings.ContainsRune(out, '\u009b') {
			t.Fatalf("raw C1 control leaked on JSON wire: %q", out)
		}
		if !strings.Contains(out, `\u0085`) || !strings.Contains(out, `\u009b`) {
			t.Fatalf("expected C1 controls escaped as \\u00xx on JSON wire: %q", out)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("escaped JSON wire output is not valid JSON: %v", err)
		}
	})

	t.Run("human output strips C1 controls", func(t *testing.T) {
		code, out, errOut := run("hospitals", "--ccaa", "15", "--human")
		if code != ExitOK {
			t.Fatalf("code=%d stderr=%q", code, errOut)
		}
		if strings.ContainsRune(out, '\u0085') || strings.ContainsRune(out, '\u009b') {
			t.Fatalf("raw C1 control leaked into --human output: %q", out)
		}
		if !strings.Contains(out, "Hospital") || !strings.Contains(out, "Orcoyen") {
			t.Fatalf("expected sanitized hospital name in --human output: %q", out)
		}
	})
}
