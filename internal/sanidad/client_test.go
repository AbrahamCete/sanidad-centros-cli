package sanidad

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func buildTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func encodeLatin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r <= 0xFF {
			out = append(out, byte(r))
		} else {
			out = append(out, '?')
		}
	}
	return out
}

func sampleCNHZip(t *testing.T) []byte {
	t.Helper()
	dir := strings.Join([]string{
		"CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail",
		"1531000730\t310121\tHospital García Orcoyen\tCalle Santa Soria 22\t\"848435000;848435001\"\t310977\tEstella-Lizarra\t31\tNavarra\t15\tC. Foral de Navarra\t31200\t108\tC11\tHospitales Generales\t2\tServicios Autonómicos\tN\t\t\tN\tgerencia@navarra.es",
		"0114000535\t140121\tHospital Valle de Los Pedroches\tCalle Juan del Rey\t957026300\t140541\tPozoblanco\t14\tCórdoba\t01\tAndalucía\t14400\t\tC11\tHospitales Generales\t2\tServicios Autonómicos\tS\t140285\tComplejo Pedroches\tS\tinfo@andalucia.es",
		"BADROW_TOO_FEW_COLS\t999999",
	}, "\r\n") + "\r\n"

	ef := strings.Join([]string{
		"CCN\tCODCNH\tNombre Centro\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tAD\tCod Concierto\tConcierto\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tEs Comlejo\tALTA\tTAC\tRMN\tGAM\tHEM\tASD\tLIT\tBCO\tALI\tSPECT\tPET\tMAMO\tDO\tDIAL",
		"1531000730\t310121\tHospital García Orcoyen\t31\tNavarra\t15\tC. Foral de Navarra\tS\t01\tSin concierto\tN\t\t\tN\tN\t2\t1\t0\t0\t0\t0\t0\t0\t0\t0\t1\t1\t12",
		"0114000535\t140121\tHospital Valle de Los Pedroches\t14\tCórdoba\t01\tAndalucía\tDC\tDC\tDC\tS\t140285\tComplejo Pedroches\tN\tS\tDC\tDC\tDC\tDC\tDC\tDC\tDC\tDC\tDC\tDC\tDC\tDC\tDC",
	}, "\r\n") + "\r\n"

	return buildTestZip(t, map[string][]byte{
		"DIRECTORIO DE CENTROS.txt": encodeLatin1(dir),
		"ESTRUCTURA FUNCIONAL.txt":  encodeLatin1(ef),
	})
}

func sampleAPZip(t *testing.T) []byte {
	t.Helper()
	return buildTestZip(t, map[string][]byte{
		"SIAP_CCAA.txt": encodeLatin1("1;\"ANDALUCÍA\"\r\n10;\"COMUNIDAD VALENCIANA\"\r\n18;\"CEUTA y MELILLA (INGESA)\"\r\n"),
		"SIAP_PROVINCIAS.txt": encodeLatin1(
			"4;\"ALMERÍA\";1\r\n46;\"VALENCIA/VALÈNCIA\";10\r\n52;\"MELILLA\";18\r\n",
		),
		"CH_MUNICIPIOS.txt": encodeLatin1(
			"\"461081\";\"46\";\"Chera\"\r\n\"40010\";\"4\";\"Abla\"\r\n\"520018\";\"52\";\"Melilla\"\r\n",
		),
		"SIAP_AREASALUD_CD.txt": encodeLatin1(
			"8613;\"DEPARTAMENTO REQUENA\";10;46\r\n8498;\"DAP ALMERÍA\";1;4\r\n",
		),
		"SIAP_ZONABASICA.txt": encodeLatin1(
			"21990;8613;\"REQUENA\"\r\n20805;8498;\"ALMERÍA\"\r\n",
		),
		"SIAP_TIPOCENTRO.txt":    encodeLatin1("1;\"CENTRO SALUD\"\r\n2;\"CONSULTORIO LOCAL\"\r\n"),
		"SIAP_MOD_GESTIONES.txt": encodeLatin1("\"1\";\"Pública Directa\"\r\n\"3\";\"Privada\"\r\n"),
		"SIAP_ACRED_DOCEN.txt":   encodeLatin1("114752;\"Familia y Comunitaria:Medicina\"\r\n"),
		"SIAP_CENTROS.txt": encodeLatin1(strings.Join([]string{
			`114744;8613;21990;2;"CHERA";1046000375;"CALLE ANTONIO SÁNCHEZ PLÁ, Nº 5";"CHERA";"962332200";"N";"461081";"46350";"AGÈNCIA VALENCIANA DE SALUT";"1"`,
			`114752;8613;21990;1;"REQUENA";1046000389;"CALLE CONSTITUCIÓN, Nº 47";"REQUENA";"962301158";"S";"461081";"46340";"AGÈNCIA VALENCIANA DE SALUT";"1"`,
			`999999;BAD_COLS`,
		}, "\r\n") + "\r\n"),
	})
}

func sampleDUEZip(t *testing.T) []byte {
	t.Helper()
	return buildTestZip(t, map[string][]byte{
		"SIAP_CCAA.txt":       encodeLatin1("1;\"ANDALUCÍA\"\r\n"),
		"SIAP_PROVINCIAS.txt": encodeLatin1("4;\"ALMERÍA\";1\r\n"),
		"CH_MUNICIPIOS.txt":   encodeLatin1("\"40010\";\"4\";\"Abla\"\r\n\"40031\";\"4\";\"Adra\"\r\n"),
		"SIAP_DISP_EXTRAS.txt": encodeLatin1(strings.Join([]string{
			`"2261";"SERVICIO DE URGENCIA DE ATENCIÓN PRIMARIA (SUAP)";"CENTRO SALUD ABLA";"04510";"ABLA";"697956216";"SUAP";"Lunes a viernes: 15h a 8h.";"40010";"SERVICIO DE URGENCIA DE ATENCIÓN PRIMARIA";"CALLE SANTOS MÁRTIRES, Nº 22"`,
			`"2262";"PUNTO DE ATENCIÓN CONTINUADA (PAC)";"CENTRO SALUD ADRA";"04770";"ADRA";"950579628";"PAC";"24 horas.";"40031";"PUNTO DE ATENCIÓN CONTINUADA";"AVENIDA PICASO, Nº 1"`,
		}, "\r\n") + "\r\n"),
	})
}

func TestValidateLoopbackBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "localhost lowercase", raw: "http://localhost:8080", want: "http://localhost:8080"},
		{name: "mixed case LOCALHOST canonicalized", raw: "HTTP://LOCALHOST:9090/", want: "http://localhost:9090"},
		{name: "ipv4 loopback", raw: "http://127.0.0.1:12345", want: "http://127.0.0.1:12345"},
		{name: "ipv6 loopback bracketed", raw: "https://[::1]:8443", want: "https://[::1]:8443"},
		{name: "empty fails closed", raw: "", wantErr: true},
		{name: "whitespace fails closed", raw: "   \t ", wantErr: true},
		{name: "non-loopback host rejected", raw: "https://www.sanidad.gob.es", wantErr: true},
		{name: "other 127.x rejected", raw: "http://127.0.0.2:8080", wantErr: true},
		{name: "ipv4-mapped ipv6 rejected", raw: "http://[::ffff:127.0.0.1]:8080", wantErr: true},
		{name: "path rejected", raw: "http://127.0.0.1:8080/api", wantErr: true},
		{name: "query rejected", raw: "http://127.0.0.1:8080?x=1", wantErr: true},
		{name: "fragment rejected", raw: "http://127.0.0.1:8080#frag", wantErr: true},
		{name: "credentials rejected", raw: "http://user:pass@127.0.0.1:8080", wantErr: true},
		{name: "empty port rejected", raw: "http://127.0.0.1:", wantErr: true},
		{name: "control char rejected", raw: "http://127.0.0.1:8080\r\n", wantErr: true},
		{name: "invalid utf8 rejected", raw: "http://localhost/\xff", wantErr: true},
		{name: "ftp scheme rejected", raw: "ftp://localhost:21", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateLoopbackBaseURL(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tt.raw, got)
				}
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("expected ValidationError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoopbackMixedCaseLocalhostBypassesHTTPProxy(t *testing.T) {
	cnhZip := sampleCNHZip(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != userAgent {
			t.Errorf("unexpected User-Agent: %q", r.Header.Get("User-Agent"))
		}
		if r.URL.Path == PathCNH2024 {
			_, _ = w.Write(cnhZip)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	mixedURL := "HTTP://LOCALHOST:" + u.Port()

	// Set bogus proxy that would break traffic if Proxy were not explicitly nil on loopback override.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	c := NewClient(WithBaseURL(mixedURL), WithRetryDelay(0))
	if !c.IsLoopbackOverride() {
		t.Fatal("expected IsLoopbackOverride() == true")
	}
	res, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 10})
	if err != nil {
		t.Fatalf("SearchHospitals via mixed-case LOCALHOST failed (possible proxy leak): %v", err)
	}
	if res.Count != 2 {
		t.Fatalf("expected 2 hospitals, got %d", res.Count)
	}
}

func TestRedirectGuard(t *testing.T) {
	cnhZip := sampleCNHZip(t)
	tests := []struct {
		name     string
		location func(baseURL string) string
		wantErr  bool
	}{
		{
			name:     "same-origin exact path allowed once",
			location: func(base string) string { return base + PathCNH2024 },
			wantErr:  false,
		},
		{
			name:     "cross-origin blocked without leaking target",
			location: func(string) string { return "http://evil.example.com/secret/token?k=1" },
			wantErr:  true,
		},
		{
			name:     "different path blocked",
			location: func(base string) string { return base + "/other/path.zip" },
			wantErr:  true,
		},
		{
			name:     "altered query blocked",
			location: func(base string) string { return base + PathCNH2024 + "?injected=1" },
			wantErr:  true,
		},
		{
			name:     "fragment blocked",
			location: func(base string) string { return base + PathCNH2024 + "#frag" },
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := hits.Add(1)
				if n == 1 {
					http.Redirect(w, r, tt.location(srv.URL), http.StatusFound)
					return
				}
				_, _ = w.Write(cnhZip)
			}))
			defer srv.Close()

			c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithCacheTTL(0))
			_, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 5})
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected redirect error, got nil")
				}
				if strings.Contains(err.Error(), "evil.example.com") || strings.Contains(err.Error(), "secret") {
					t.Fatalf("error leaked raw redirect URL: %v", err)
				}
				if hits.Load() != 1 {
					t.Fatalf("redirect error must not retry; hits=%d", hits.Load())
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRetryPolicy(t *testing.T) {
	cnhZip := sampleCNHZip(t)
	tests := []struct {
		name         string
		status       int
		retryAfter   []string
		secondOK     bool
		wantAttempts int32
		wantErr      bool
		wantNotFound bool
		wantBlocked  bool
	}{
		{name: "403 zero retries", status: 403, wantAttempts: 1, wantErr: true, wantBlocked: true},
		{name: "429 zero retries", status: 429, retryAfter: []string{"1"}, wantAttempts: 1, wantErr: true, wantBlocked: true},
		{name: "404 zero retries not found", status: 404, wantAttempts: 1, wantErr: true, wantNotFound: true},
		{name: "500 zero retries", status: 500, wantAttempts: 1, wantErr: true},
		{name: "502 zero retries", status: 502, wantAttempts: 1, wantErr: true},
		{name: "504 zero retries", status: 504, wantAttempts: 1, wantErr: true},
		{name: "503 absent Retry-After retries once", status: 503, secondOK: true, wantAttempts: 2, wantErr: false},
		{name: "503 valid Retry-After<=5s retries once", status: 503, retryAfter: []string{" 2\t"}, secondOK: true, wantAttempts: 2, wantErr: false},
		{name: "503 exact Retry-After=5s retries once", status: 503, retryAfter: []string{"5"}, secondOK: true, wantAttempts: 2, wantErr: false},
		{name: "503 Retry-After>5s fails closed zero retry", status: 503, retryAfter: []string{"6"}, secondOK: true, wantAttempts: 1, wantErr: true},
		{name: "503 Retry-After max int64 fails closed zero retry", status: 503, retryAfter: []string{"9223372036854775807"}, secondOK: true, wantAttempts: 1, wantErr: true},
		{name: "503 Retry-After 2^55 wraparound fails closed zero retry", status: 503, retryAfter: []string{"36028797018963968"}, secondOK: true, wantAttempts: 1, wantErr: true},
		{name: "503 Retry-After 18446744073709 fails closed zero retry", status: 503, retryAfter: []string{"18446744073709"}, secondOK: true, wantAttempts: 1, wantErr: true},
		{name: "503 blank Retry-After fails closed zero retry", status: 503, retryAfter: []string{"   "}, secondOK: true, wantAttempts: 1, wantErr: true},
		{name: "503 conflicting multi-header fails closed", status: 503, retryAfter: []string{"1", "2"}, secondOK: true, wantAttempts: 1, wantErr: true},
		{name: "503 negative Retry-After fails closed", status: 503, retryAfter: []string{"-1"}, secondOK: true, wantAttempts: 1, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var attempts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := attempts.Add(1)
				if n == 2 && tt.secondOK {
					_, _ = w.Write(cnhZip)
					return
				}
				for _, ra := range tt.retryAfter {
					w.Header().Add("Retry-After", ra)
				}
				w.WriteHeader(tt.status)
			}))
			defer srv.Close()

			c := NewClient(
				WithBaseURL(srv.URL),
				WithRetryDelay(0),
				WithCacheTTL(0),
				WithSleepFunc(func(context.Context, time.Duration) error { return nil }),
			)
			_, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 5})
			if attempts.Load() != tt.wantAttempts {
				t.Fatalf("attempts=%d, want %d (err=%v)", attempts.Load(), tt.wantAttempts, err)
			}
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantNotFound {
				var nf *NotFoundError
				if !errors.As(err, &nf) {
					t.Fatalf("expected NotFoundError, got %T", err)
				}
			}
			if tt.wantBlocked {
				var ue *UpstreamError
				if !errors.As(err, &ue) || !ue.Blocked {
					t.Fatalf("expected Blocked UpstreamError, got %T: %v", err, err)
				}
			}
		})
	}
}

func TestCacheAndSingleflightCoalescing(t *testing.T) {
	cnhZip := sampleCNHZip(t)

	t.Run("coalesces concurrent requests and serves warm cache", func(t *testing.T) {
		var hits atomic.Int32
		gate := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			<-gate
			_, _ = w.Write(cnhZip)
		}))
		defer srv.Close()

		now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
		c := NewClient(WithBaseURL(srv.URL), WithNowFunc(func() time.Time { return now }), WithRetryDelay(0))

		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				_, errs[idx] = c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 10})
			}(i)
		}
		time.Sleep(30 * time.Millisecond)
		close(gate)
		wg.Wait()

		for i, err := range errs {
			if err != nil {
				t.Fatalf("caller %d failed: %v", i, err)
			}
		}
		if hits.Load() != 1 {
			t.Fatalf("expected 1 upstream hit across 4 coalesced callers, got %d", hits.Load())
		}

		// Warm cache hit within 30 min TTL.
		now = now.Add(29 * time.Minute)
		res, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 10})
		if err != nil || !res.Cached || hits.Load() != 1 {
			t.Fatalf("expected warm cache hit (cached=%v hits=%d err=%v)", res != nil && res.Cached, hits.Load(), err)
		}

		// Expired after 31 min triggers fresh fetch.
		now = now.Add(2 * time.Minute)
		res2, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 10})
		if err != nil || res2.Cached || hits.Load() != 2 {
			t.Fatalf("expected cache expiry refetch (cached=%v hits=%d err=%v)", res2 != nil && res2.Cached, hits.Load(), err)
		}
	})

	t.Run("canceled leader does not cache error and unblocks waiter", func(t *testing.T) {
		var hits atomic.Int32
		firstStarted := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := hits.Add(1)
			if n == 1 {
				close(firstStarted)
				<-r.Context().Done()
				return
			}
			_, _ = w.Write(cnhZip)
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))
		ctx1, cancel1 := context.WithCancel(context.Background())

		errCh1 := make(chan error, 1)
		go func() {
			_, err := c.SearchHospitals(ctx1, HospitalSearchFilter{Limit: 5})
			errCh1 <- err
		}()
		<-firstStarted

		errCh2 := make(chan error, 1)
		go func() {
			_, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 5})
			errCh2 <- err
		}()
		time.Sleep(25 * time.Millisecond)
		cancel1()

		if err := <-errCh1; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected leader context.Canceled, got %v", err)
		}
		if err := <-errCh2; err != nil {
			t.Fatalf("expected waiter to recover and succeed, got %v", err)
		}
		if hits.Load() != 2 {
			t.Fatalf("expected 2 hits (canceled leader + waiter retry), got %d", hits.Load())
		}
	})
}

func TestZipBombAndPathTraversalProtection(t *testing.T) {
	t.Run("rejects archive with >64 entries", func(t *testing.T) {
		files := make(map[string][]byte, 65)
		for i := 0; i < 65; i++ {
			files[strings.Repeat("a", 1)+string(rune('0'+i%10))+strings.Repeat("b", i+1)+".txt"] = []byte("x")
		}
		zb := buildTestZip(t, files)
		_, err := extractZipMembers(zb, map[string]bool{"DIRECTORIO DE CENTROS.txt": true})
		if err == nil || !strings.Contains(err.Error(), "maximum of 64 entries") {
			t.Fatalf("expected max entries error, got %v", err)
		}
	})

	t.Run("rejects path traversal and unsafe member names", func(t *testing.T) {
		badNames := []string{"../evil.txt", "/etc/passwd", `dir\file.txt`, "C:evil.txt", "a/../../b.txt"}
		for _, name := range badNames {
			zb := buildTestZip(t, map[string][]byte{name: []byte("hi")})
			if _, err := extractZipMembers(zb, map[string]bool{name: true}); err == nil {
				t.Fatalf("expected error for unsafe zip entry %q", name)
			}
		}
	})

	t.Run("rejects duplicate member names", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for i := 0; i < 2; i++ {
			w, _ := zw.Create("DIRECTORIO DE CENTROS.txt")
			_, _ = w.Write([]byte("a"))
		}
		_ = zw.Close()
		_, err := extractZipMembers(buf.Bytes(), map[string]bool{"DIRECTORIO DE CENTROS.txt": true})
		if err == nil || !strings.Contains(err.Error(), "duplicate member") {
			t.Fatalf("expected duplicate member error, got %v", err)
		}
	})

	t.Run("rejects per-entry decompressed ZIP bomb >16 MiB", func(t *testing.T) {
		// 17 MiB of zeros compresses to ~17 KiB inside the ZIP!
		big := bytes.Repeat([]byte{'0'}, maxZipEntryDecompressed+1024)
		zb := buildTestZip(t, map[string][]byte{"DIRECTORIO DE CENTROS.txt": big})
		_, err := extractZipMembers(zb, map[string]bool{"DIRECTORIO DE CENTROS.txt": true})
		if err == nil || !strings.Contains(err.Error(), "decompressed") {
			t.Fatalf("expected decompressed bomb error, got %v", err)
		}
	})

	t.Run("rejects total archive decompressed >32 MiB", func(t *testing.T) {
		chunk := bytes.Repeat([]byte{'A'}, 12<<20) // 12 MiB each * 3 = 36 MiB > 32 MiB
		zb := buildTestZip(t, map[string][]byte{
			"a.txt": chunk,
			"b.txt": chunk,
			"c.txt": chunk,
		})
		_, err := extractZipMembers(zb, map[string]bool{"a.txt": true, "b.txt": true, "c.txt": true})
		if err == nil || !strings.Contains(err.Error(), "total decompressed") {
			t.Fatalf("expected total decompressed error, got %v", err)
		}
	})
}

func TestDecodeISO88591AndFoldSearch(t *testing.T) {
	// ISO-8859-1 bytes for "A Coruña / València Nº 5 — España" (without em-dash since em-dash isn't Latin-1)
	raw := []byte{'A', ' ', 'C', 'o', 'r', 'u', 0xF1, 'a', ' ', 'V', 'a', 'l', 0xE8, 'n', 'c', 'i', 'a', ' ', 'N', 0xBA, ' ', '5'}
	got := DecodeISO88591(raw)
	want := "A Coruña València Nº 5"
	if got != want {
		t.Fatalf("DecodeISO88591 = %q, want %q", got, want)
	}
	if FoldSearch("Ávila / A Coruña / València") != "avila a coruna valencia" {
		t.Fatalf("FoldSearch mismatch: %q", FoldSearch("Ávila / A Coruña / València"))
	}
}

func TestQueriesCNH_AP_DUE_DataHonesty(t *testing.T) {
	cnhZip := sampleCNHZip(t)
	apZip := sampleAPZip(t)
	dueZip := sampleDUEZip(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case PathCNH2024:
			_, _ = w.Write(cnhZip)
		case PathAP2026:
			_, _ = w.Write(apZip)
		case PathDUE2025:
			_, _ = w.Write(dueZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0))

	// 1. Hospitals search + missing bed count honesty with --min-beds
	minBeds := 50
	hRes, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{MinBeds: &minBeds, Limit: 10})
	if err != nil {
		t.Fatalf("SearchHospitals: %v", err)
	}
	if hRes.Count != 1 || hRes.Hospitals[0].CODCNH != "310121" || hRes.Hospitals[0].Beds == nil || *hRes.Hospitals[0].Beds != 108 {
		t.Fatalf("unexpected hospitals result: %+v", hRes)
	}
	joinedWarn := strings.Join(hRes.Warnings, " | ")
	if !strings.Contains(joinedWarn, "skipped 1 malformed") || !strings.Contains(joinedWarn, "excluded 1 hospital(s) with missing") {
		t.Fatalf("expected malformed row + missing beds warnings, got: %v", hRes.Warnings)
	}

	// 2. GetHospital detail with functional structure (both numeric and DC complex-aggregated)
	d1, err := c.GetHospital(context.Background(), "310121")
	if err != nil {
		t.Fatalf("GetHospital(310121): %v", err)
	}
	if d1.Hospital.FunctionalStructure == nil || d1.Hospital.FunctionalStructure.Equipment == nil ||
		d1.Hospital.FunctionalStructure.Equipment.TAC == nil || *d1.Hospital.FunctionalStructure.Equipment.TAC != 2 {
		t.Fatalf("expected TAC=2 in functional structure, got %+v", d1.Hospital.FunctionalStructure)
	}
	d2, err := c.GetHospital(context.Background(), "140121")
	if err != nil {
		t.Fatalf("GetHospital(140121): %v", err)
	}
	if d2.Hospital.Beds != nil {
		t.Fatalf("missing CAMAS must stay nil, got %v", *d2.Hospital.Beds)
	}
	if d2.Hospital.FunctionalStructure == nil || !d2.Hospital.FunctionalStructure.ComplexAggregated || d2.Hospital.FunctionalStructure.Equipment != nil {
		t.Fatalf("DC rows must set ComplexAggregated=true and omit fabricated 0 equipment, got %+v", d2.Hospital.FunctionalStructure)
	}

	// Not found hospital -> NotFoundError
	if _, err := c.GetHospital(context.Background(), "999999"); !errors.As(err, new(*NotFoundError)) {
		t.Fatalf("expected NotFoundError, got %v", err)
	}

	// 3. Primary Care + teaching filter + accent-insensitive search + CCAA 19 note
	teachTrue := true
	apRes, err := c.SearchPrimaryCare(context.Background(), PrimaryCareFilter{CCAA: "10", Teaching: &teachTrue, Query: "constitucion", Limit: 10})
	if err != nil {
		t.Fatalf("SearchPrimaryCare: %v", err)
	}
	if apRes.Count != 1 || apRes.Centers[0].CenterID != "114752" || !strings.Contains(apRes.Centers[0].TeachingSpecialties, "Familia") {
		t.Fatalf("unexpected primary care result: %+v", apRes)
	}
	apNote, err := c.SearchPrimaryCare(context.Background(), PrimaryCareFilter{CCAA: "19", Limit: 10})
	if err != nil || len(apNote.Notes) == 0 {
		t.Fatalf("expected SIAP Melilla CCAA 19 note, got err=%v notes=%v", err, apNote)
	}

	// 4. Health zones with exact center counts
	zRes, err := c.ListHealthZones(context.Background(), HealthZonesFilter{CCAA: "valenciana", Limit: 10})
	if err != nil {
		t.Fatalf("ListHealthZones: %v", err)
	}
	if zRes.Count != 1 || zRes.Zones[0].ZoneCode != "21990" || zRes.Zones[0].CenterCount == nil || *zRes.Zones[0].CenterCount != 2 {
		t.Fatalf("unexpected health zones result: %+v", zRes)
	}

	// 5. Emergency devices
	eRes, err := c.SearchEmergencyCare(context.Background(), EmergencyDevicesFilter{Province: "4", Type: "SUAP", Limit: 10})
	if err != nil {
		t.Fatalf("SearchEmergencyCare: %v", err)
	}
	if eRes.Count != 1 || eRes.Devices[0].DeviceID != "2261" || eRes.Devices[0].Municipality != "Abla" {
		t.Fatalf("unexpected emergency result: %+v", eRes)
	}
}

func TestRedactSensitive(t *testing.T) {
	in := "failed to fetch https://user:secret@example.com/a\u202eb?token=abc bearer: xyz123"
	got := RedactSensitive(in)
	if strings.Contains(got, "secret") || strings.Contains(got, "xyz123") || strings.Contains(got, "\u202e") || strings.Contains(got, "example.com") {
		t.Fatalf("RedactSensitive failed to scrub sensitive/BiDi content: %q", got)
	}
}

func TestCompressedBodyCapZeroRetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		chunk := bytes.Repeat([]byte("Z"), 64*1024)
		for written := 0; written <= maxCompressedBytes+64*1024; written += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	c := NewClient(WithBaseURL(srv.URL), WithRetryDelay(0), WithCacheTTL(0))
	_, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 5})
	if err == nil || !strings.Contains(err.Error(), "compressed cap") {
		t.Fatalf("expected compressed cap error, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("body cap must not retry; hits=%d", hits.Load())
	}
}

func TestReadBoundedBodyExactLimit(t *testing.T) {
	exact := bytes.Repeat([]byte("a"), 1024)
	got, err := readBoundedBody(bytes.NewReader(exact), 1024)
	if err != nil || len(got) != 1024 {
		t.Fatalf("exact limit should pass, got len=%d err=%v", len(got), err)
	}
	over := bytes.Repeat([]byte("a"), 1025)
	if _, err := readBoundedBody(bytes.NewReader(over), 1024); !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("expected errBodyTooLarge, got %v", err)
	}
	if _, err := readBoundedBody(io.LimitReader(bytes.NewReader(nil), 0), 1024); err != nil {
		t.Fatalf("empty reader should not error: %v", err)
	}
}

func TestParseRetryAfterStrictlyBoundaries(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	fallback := 500 * time.Millisecond
	tests := []struct {
		name      string
		headers   []string
		wantDelay time.Duration
		wantRetry bool
	}{
		{name: "absent header uses fallback", headers: nil, wantDelay: fallback, wantRetry: true},
		{name: "blank fails closed", headers: []string{"   "}, wantRetry: false},
		{name: "conflicting headers fail closed", headers: []string{"1", "2"}, wantRetry: false},
		{name: "negative fails closed", headers: []string{"-1"}, wantRetry: false},
		{name: "exact max 5s retries", headers: []string{"5"}, wantDelay: 5 * time.Second, wantRetry: true},
		{name: "6s fails closed", headers: []string{"6"}, wantRetry: false},
		{name: "max int64 fails closed", headers: []string{"9223372036854775807"}, wantRetry: false},
		{name: "2^55 nanosecond wraparound fails closed", headers: []string{"36028797018963968"}, wantRetry: false},
		{name: "18446744073709 fails closed", headers: []string{"18446744073709"}, wantRetry: false},
		{name: "overflow beyond int64 fails closed", headers: []string{"99999999999999999999999999"}, wantRetry: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			delay, retryable, _ := parseRetryAfterStrictly(tt.headers, now, fallback)
			if retryable != tt.wantRetry {
				t.Fatalf("retryable=%v, want %v (delay=%v)", retryable, tt.wantRetry, delay)
			}
			if tt.wantRetry && delay != tt.wantDelay {
				t.Fatalf("delay=%v, want %v", delay, tt.wantDelay)
			}
			if !tt.wantRetry && delay != 0 {
				t.Fatalf("fail-closed delay must be 0, got %v", delay)
			}
		})
	}
}

func TestZipNonTargetMemberCaps(t *testing.T) {
	t.Run("rejects oversize non-target member declared uncompressed size", func(t *testing.T) {
		big := bytes.Repeat([]byte{'h'}, maxZipEntryDecompressed+1024)
		zb := buildTestZip(t, map[string][]byte{
			"DIRECTORIO DE CENTROS.txt": []byte("small"),
			"big_hidden.bin":            big,
		})
		_, err := extractZipMembers(zb, map[string]bool{"DIRECTORIO DE CENTROS.txt": true})
		if err == nil || !strings.Contains(err.Error(), "decompressed") {
			t.Fatalf("expected oversize non-target member rejection, got %v", err)
		}
	})

	t.Run("rejects total declared uncompressed size across non-target members", func(t *testing.T) {
		chunk := bytes.Repeat([]byte{'H'}, 12<<20) // 3 x 12 MiB non-target = 36 MiB > 32 MiB
		zb := buildTestZip(t, map[string][]byte{
			"DIRECTORIO DE CENTROS.txt": []byte("small"),
			"hidden_a.bin":              chunk,
			"hidden_b.bin":              chunk,
			"hidden_c.bin":              chunk,
		})
		_, err := extractZipMembers(zb, map[string]bool{"DIRECTORIO DE CENTROS.txt": true})
		if err == nil || !strings.Contains(err.Error(), "total decompressed") {
			t.Fatalf("expected total decompressed rejection for non-target members, got %v", err)
		}
	})
}

func TestRedactSensitiveCredentialPatterns(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		forbid   []string
		wantPart string
	}{
		{
			name:     "authorization bearer header",
			in:       "Authorization: Bearer abc123",
			forbid:   []string{"abc123"},
			wantPart: "[redacted]",
		},
		{
			name:     "authorization bearer with extra token",
			in:       "authorization = Bearer tok998877",
			forbid:   []string{"tok998877"},
			wantPart: "[redacted]",
		},
		{
			name:     "bare bearer token",
			in:       "request failed with Bearer abc123",
			forbid:   []string{"abc123"},
			wantPart: "[redacted]",
		},
		{
			name:     "combined URL credential and BiDi",
			in:       "failed to fetch https://user:secret@example.com/a\u202eb?token=abc bearer: xyz123",
			forbid:   []string{"secret", "xyz123", "\u202e", "example.com"},
			wantPart: "[redacted-url]",
		},
		{
			name:     "password and api key assignments",
			in:       "password=hunter2 api_key: sk-123",
			forbid:   []string{"hunter2", "sk-123"},
			wantPart: "[redacted]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactSensitive(tt.in)
			for _, bad := range tt.forbid {
				if strings.Contains(got, bad) {
					t.Fatalf("RedactSensitive leaked %q: %q", bad, got)
				}
			}
			if !strings.Contains(got, tt.wantPart) {
				t.Fatalf("RedactSensitive = %q, want substring %q", got, tt.wantPart)
			}
		})
	}
}

func TestSIAPOptionalLookupWarnings(t *testing.T) {
	baseFiles := func() map[string][]byte {
		return map[string][]byte{
			"SIAP_CCAA.txt":         encodeLatin1("10;\"COMUNIDAD VALENCIANA\"\r\n"),
			"SIAP_PROVINCIAS.txt":   encodeLatin1("46;\"VALENCIA/VALÈNCIA\";10\r\n"),
			"CH_MUNICIPIOS.txt":     encodeLatin1("\"461081\";\"46\";\"Chera\"\r\n"),
			"SIAP_AREASALUD_CD.txt": encodeLatin1("8613;\"DEPARTAMENTO REQUENA\";10;46\r\n"),
			"SIAP_ZONABASICA.txt":   encodeLatin1("21990;8613;\"REQUENA\"\r\n"),
			"SIAP_CENTROS.txt": encodeLatin1(
				`114744;8613;21990;2;"CHERA";1046000375;"CALLE ANTONIO SÁNCHEZ PLÁ, Nº 5";"CHERA";"962332200";"N";"461081";"46350";"AGÈNCIA VALENCIANA DE SALUT";"1"` + "\r\n",
			),
		}
	}

	t.Run("clean optional lookups emit no warnings", func(t *testing.T) {
		parsed, err := parseAP2026Zip(sampleAPZip(t))
		if err != nil {
			t.Fatalf("parseAP2026Zip: %v", err)
		}
		for _, w := range parsed.warnings {
			if strings.Contains(w, "SIAP_TIPOCENTRO.txt") || strings.Contains(w, "SIAP_MOD_GESTIONES.txt") || strings.Contains(w, "SIAP_ACRED_DOCEN.txt") {
				t.Fatalf("unexpected optional lookup warning on clean data: %v", parsed.warnings)
			}
		}
	})

	t.Run("malformed optional lookup rows are counted in warnings", func(t *testing.T) {
		files := baseFiles()
		files["SIAP_TIPOCENTRO.txt"] = encodeLatin1("1;\"CENTRO SALUD\"\r\nBROKEN_ROW\r\n;\r\n")
		files["SIAP_MOD_GESTIONES.txt"] = encodeLatin1("\"1\";\"Pública Directa\"\r\n2;A;EXTRA\r\n")
		files["SIAP_ACRED_DOCEN.txt"] = encodeLatin1("114752;\"Familia\"\r\nBAD\r\n")
		parsed, err := parseAP2026Zip(buildTestZip(t, files))
		if err != nil {
			t.Fatalf("parseAP2026Zip: %v", err)
		}
		warnings := strings.Join(parsed.warnings, " | ")
		for _, want := range []string{
			"skipped 2 malformed row(s) in SIAP_TIPOCENTRO.txt",
			"skipped 1 malformed row(s) in SIAP_MOD_GESTIONES.txt",
			"skipped 1 malformed row(s) in SIAP_ACRED_DOCEN.txt",
		} {
			if !strings.Contains(warnings, want) {
				t.Fatalf("expected warning %q, got: %v", want, parsed.warnings)
			}
		}
	})

	t.Run("parse failure in optional lookup emits warning and keeps centers", func(t *testing.T) {
		files := baseFiles()
		files["SIAP_TIPOCENTRO.txt"] = encodeLatin1("\"unterminated")
		parsed, err := parseAP2026Zip(buildTestZip(t, files))
		if err != nil {
			t.Fatalf("parseAP2026Zip: %v", err)
		}
		if len(parsed.centers) != 1 {
			t.Fatalf("expected 1 center despite optional lookup parse error, got %d", len(parsed.centers))
		}
		warnings := strings.Join(parsed.warnings, " | ")
		if !strings.Contains(warnings, "failed to parse optional SIAP_TIPOCENTRO.txt") {
			t.Fatalf("expected optional lookup parse failure warning, got: %v", parsed.warnings)
		}
	})
}

func TestCNHFunctionalStructureHeaderValidation(t *testing.T) {
	validHeader := "CCN\tCODCNH\tNombre Centro\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tAD\tCod Concierto\tConcierto\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tEs Comlejo\tALTA\tTAC\tRMN\tGAM\tHEM\tASD\tLIT\tBCO\tALI\tSPECT\tPET\tMAMO\tDO\tDIAL"
	row := "1531000730\t310121\tHospital\t31\tNavarra\t15\tNavarra\tS\t01\tSin concierto\tN\t\t\tN\tN\t2\t1\t0\t0\t0\t0\t0\t0\t0\t0\t1\t1\t12"
	makeEF := func(header string) []byte {
		return encodeLatin1(header + "\r\n" + row + "\r\n")
	}

	t.Run("valid header accepted", func(t *testing.T) {
		m, _, err := parseCNHFunctionalStructure(makeEF(validHeader))
		if err != nil || len(m) != 1 {
			t.Fatalf("expected valid header to parse, got len=%d err=%v", len(m), err)
		}
	})

	t.Run("reordered equipment headers rejected with column mismatch", func(t *testing.T) {
		cols := strings.Split(validHeader, "\t")
		cols[15], cols[16] = cols[16], cols[15]
		_, _, err := parseCNHFunctionalStructure(makeEF(strings.Join(cols, "\t")))
		if err == nil || !strings.Contains(err.Error(), "header mismatch") {
			t.Fatalf("expected header mismatch error, got %v", err)
		}
	})

	t.Run("renamed late header rejected", func(t *testing.T) {
		bad := strings.Replace(validHeader, "Es Comlejo", "Es Complejo", 1)
		_, _, err := parseCNHFunctionalStructure(makeEF(bad))
		if err == nil || !strings.Contains(err.Error(), "header mismatch") {
			t.Fatalf("expected header mismatch error, got %v", err)
		}
	})

	t.Run("pipeline surfaces invalid EF as warning without mislabeling", func(t *testing.T) {
		cols := strings.Split(validHeader, "\t")
		cols[15], cols[16] = cols[16], cols[15]
		badEF := string(encodeLatin1(strings.Join(cols, "\t") + "\r\n" + row + "\r\n"))
		dir := strings.Join([]string{
			"CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail",
			"1531000730\t310121\tHospital\tCalle 1\t848435000\t310977\tEstella\t31\tNavarra\t15\tNavarra\t31200\t108\tC11\tHospitales Generales\t2\tServicios Autonómicos\tN\t\t\tN\tx@example.es",
		}, "\r\n") + "\r\n"
		zb := buildTestZip(t, map[string][]byte{
			"DIRECTORIO DE CENTROS.txt": encodeLatin1(dir),
			"ESTRUCTURA FUNCIONAL.txt":  encodeLatin1(badEF),
		})
		parsed, err := parseCNH2024Zip(zb)
		if err != nil {
			t.Fatalf("parseCNH2024Zip: %v", err)
		}
		if len(parsed.hospitals) != 1 || parsed.hospitals[0].FunctionalStructure != nil {
			t.Fatalf("mislabeled functional structure must not attach, got %+v", parsed.hospitals[0].FunctionalStructure)
		}
		if !strings.Contains(strings.Join(parsed.warnings, " | "), "optional ESTRUCTURA FUNCIONAL.txt could not be parsed") {
			t.Fatalf("expected EF parse warning, got %v", parsed.warnings)
		}
	})
}

func TestPermanentTLSAndInvalidGzipAreNonRetryable(t *testing.T) {
	t.Run("permanent TLS verification error does not retry", func(t *testing.T) {
		var conns atomic.Int32
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("handler must not be reached on untrusted TLS certificate")
		}))
		srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				conns.Add(1)
			}
		}
		srv.StartTLS()
		defer srv.Close()

		c := NewClient(
			WithBaseURL(srv.URL),
			WithRetryDelay(0),
			WithCacheTTL(0),
			WithSleepFunc(func(context.Context, time.Duration) error {
				t.Error("permanent TLS error must not sleep/retry")
				return nil
			}),
		)
		_, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 5})
		if err == nil || !strings.Contains(err.Error(), "TLS verification failed") {
			t.Fatalf("expected TLS verification error, got %v", err)
		}
		if conns.Load() != 1 {
			t.Fatalf("permanent TLS error must make exactly 1 connection, got %d", conns.Load())
		}
	})

	t.Run("invalid gzip response body does not retry", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("this is not a valid gzip stream"))
		}))
		defer srv.Close()

		c := NewClient(
			WithBaseURL(srv.URL),
			WithRetryDelay(0),
			WithCacheTTL(0),
			WithSleepFunc(func(context.Context, time.Duration) error {
				t.Error("invalid gzip body must not sleep/retry")
				return nil
			}),
		)
		_, err := c.SearchHospitals(context.Background(), HospitalSearchFilter{Limit: 5})
		if err == nil {
			t.Fatal("expected gzip decompression error, got nil")
		}
		if hits.Load() != 1 {
			t.Fatalf("invalid gzip body must not retry; hits=%d", hits.Load())
		}
	})
}
