package mcp

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AbrahamCete/sanidad-centros-cli/internal/sanidad"
)

func buildMCPTestZip(t *testing.T, files map[string]string) []byte {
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

func startMockMCPServer(t *testing.T, delay time.Duration, hitCounter *atomic.Int32) *httptest.Server {
	t.Helper()
	cnhZip := buildMCPTestZip(t, map[string]string{
		"DIRECTORIO DE CENTROS.txt": strings.Join([]string{
			"CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail",
			"1531000730\t310121\tHospital García Orcoyen\u202e\tCalle Santa Soria 22\t848435000\t310977\tEstella-Lizarra\t31\tNavarra\t15\tC. Foral de Navarra\t31200\t108\tC11\tHospitales Generales\t2\tServicios Autonómicos\tN\t\t\tN\tgerencia@navarra.es",
		}, "\r\n") + "\r\n",
	})
	apZip := buildMCPTestZip(t, map[string]string{
		"SIAP_CCAA.txt":          "10;\"COMUNIDAD VALENCIANA\"\r\n",
		"SIAP_PROVINCIAS.txt":    "46;\"VALENCIA/VALÈNCIA\";10\r\n",
		"CH_MUNICIPIOS.txt":      "\"461081\";\"46\";\"Chera\"\r\n",
		"SIAP_AREASALUD_CD.txt":  "8613;\"DEPARTAMENTO REQUENA\";10;46\r\n",
		"SIAP_ZONABASICA.txt":    "21990;8613;\"REQUENA\"\r\n",
		"SIAP_TIPOCENTRO.txt":    "1;\"CENTRO SALUD\"\r\n2;\"CONSULTORIO LOCAL\"\r\n",
		"SIAP_MOD_GESTIONES.txt": "\"1\";\"Pública Directa\"\r\n",
		"SIAP_CENTROS.txt":       `114744;8613;21990;2;"CHERA";1046000375;"CALLE ANTONIO SÁNCHEZ PLÁ, Nº 5";"CHERA";"962332200";"N";"461081";"46350";"AGÈNCIA VALENCIANA DE SALUT";"1"` + "\r\n",
	})
	dueZip := buildMCPTestZip(t, map[string]string{
		"SIAP_CCAA.txt":        "1;\"ANDALUCÍA\"\r\n",
		"SIAP_PROVINCIAS.txt":  "4;\"ALMERÍA\";1\r\n",
		"CH_MUNICIPIOS.txt":    "\"40010\";\"4\";\"Abla\"\r\n",
		"SIAP_DISP_EXTRAS.txt": `"2261";"SERVICIO DE URGENCIA (SUAP)";"CENTRO SALUD ABLA";"04510";"ABLA";"697956216";"SUAP";"24 horas.";"40010";"SUAP";"CALLE SANTOS MÁRTIRES, Nº 22"` + "\r\n",
	})

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hitCounter != nil {
			hitCounter.Add(1)
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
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

func runBatch(t *testing.T, client *sanidad.Client, lines []string) ([]map[string]any, string, error) {
	t.Helper()
	var in bytes.Buffer
	for _, l := range lines {
		in.WriteString(l)
		in.WriteByte('\n')
	}
	var out bytes.Buffer
	err := ServeStdio(context.Background(), client, "0.1.0", &in, &out)
	rawOut := out.String()
	var parsed []map[string]any
	sc := bufio.NewScanner(strings.NewReader(rawOut))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m map[string]any
		if uerr := json.Unmarshal([]byte(line), &m); uerr != nil {
			t.Fatalf("invalid JSON response line %q: %v", line, uerr)
		}
		parsed = append(parsed, m)
	}
	return parsed, rawOut, err
}

func TestMCPThreePhaseHandshakeAndAllFiveTools(t *testing.T) {
	var hits atomic.Int32
	srv := startMockMCPServer(t, 0, &hits)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	lines := []string{
		// Phase 0: tools/list rejected before initialize
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		// Phase 0 -> 1: initialize
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		// Phase 1: tools/list STILL rejected before notifications/initialized!
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		// Phase 1: duplicate initialize rejected
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		// Phase 1 -> 2: notifications/initialized
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		// Phase 2: tools/list succeeds
		`{"jsonrpc":"2.0","id":5,"method":"tools/list"}`,
		// All 5 tools
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{"ccaa":"15"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"sanidad_get_hospital","arguments":{"codcnh":"310121"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"sanidad_search_primary_care","arguments":{"ccaa":"10"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"sanidad_list_health_zones","arguments":{"province":"46"}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"sanidad_search_emergency_care","arguments":{"type":"SUAP"}}}`,
		// Pre-I/O validation failure (returns isError: true)
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"sanidad_get_hospital","arguments":{"codcnh":"abc"}}}`,
	}

	resps, rawOut, err := runBatch(t, client, lines)
	if err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	if len(resps) != 11 {
		t.Fatalf("expected 11 responses, got %d: %s", len(resps), rawOut)
	}

	byID := make(map[int]map[string]any, len(resps))
	for _, r := range resps {
		if f, ok := r["id"].(float64); ok {
			byID[int(f)] = r
		}
	}

	// Verify 3-phase handshake enforcement
	if byID[1]["error"] == nil {
		t.Fatalf("id 1 (tools/list before initialize) must error: %v", byID[1])
	}
	if byID[2]["result"] == nil {
		t.Fatalf("id 2 (initialize) must succeed: %v", byID[2])
	}
	if byID[3]["error"] == nil {
		t.Fatalf("id 3 (tools/list before notifications/initialized) must error: %v", byID[3])
	}
	if byID[4]["error"] == nil {
		t.Fatalf("id 4 (duplicate initialize) must error: %v", byID[4])
	}

	// Verify all 5 tools + explicit 4 boolean annotations + additionalProperties:false
	listRes := byID[5]["result"].(map[string]any)
	tools := listRes["tools"].([]any)
	if len(tools) != 5 {
		t.Fatalf("expected 5 tools, got %d", len(tools))
	}
	for _, rawTool := range tools {
		td := rawTool.(map[string]any)
		ann := td["annotations"].(map[string]any)
		if ann["readOnlyHint"] != true || ann["destructiveHint"] != false || ann["idempotentHint"] != true || ann["openWorldHint"] != true {
			t.Fatalf("tool %v has unexpected annotations: %v", td["name"], ann)
		}
		schema := td["inputSchema"].(map[string]any)
		if schema["additionalProperties"] != false {
			t.Fatalf("tool %v missing additionalProperties:false", td["name"])
		}
	}

	// Verify all 5 tool calls succeeded (isError omitted/false)
	for id := 6; id <= 10; id++ {
		res, ok := byID[id]["result"].(map[string]any)
		if !ok || res["isError"] == true {
			t.Fatalf("tool call id=%d failed: %v", id, byID[id])
		}
	}

	// Verify BiDi U+202E in hospital name was escaped on the wire!
	if strings.Contains(rawOut, "\u202e") {
		t.Fatalf("raw U+202E BiDi rune leaked unescaped on MCP wire")
	}

	// Verify pre-I/O validation error returned isError: true
	errToolRes := byID[11]["result"].(map[string]any)
	if errToolRes["isError"] != true {
		t.Fatalf("expected isError:true for invalid codcnh, got %v", byID[11])
	}
}

func TestMCPWholeFrameValidationAndSecurity(t *testing.T) {
	var hits atomic.Int32
	srv := startMockMCPServer(t, 0, &hits)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	deepNested := strings.Repeat(`{"a":`, 65) + `1` + strings.Repeat(`}`, 65)
	longID := `"` + strings.Repeat("x", maxEncodedRequestIDBytes+10) + `"`

	lines := []string{
		// Unpaired UTF-16 surrogate
		`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"x":"\uD800"}}}`,
		// Depth > 64 (root-inclusive)
		`{"jsonrpc":"2.0","id":2,"method":"ping","params":{"_meta":` + deepNested + `}}`,
		// Recursive duplicate key
		`{"jsonrpc":"2.0","id":3,"method":"ping","params":{"_meta":{"a":1,"a":2}}}`,
		// Hybrid request/response envelope
		`{"jsonrpc":"2.0","id":4,"method":"ping","result":{}}`,
		// Unexpected top-level field
		`{"jsonrpc":"2.0","id":5,"method":"ping","arguments":{}}`,
		// Wire ID > 1024 B
		`{"jsonrpc":"2.0","id":` + longID + `,"method":"ping"}`,
		// Non-exact numeric ID (float)
		`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`,
		// Valid ping to confirm server stays healthy
		`{"jsonrpc":"2.0","id":"ok","method":"ping"}`,
	}

	resps, _, err := runBatch(t, client, lines)
	if err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if len(resps) != 8 {
		t.Fatalf("expected 8 responses, got %d", len(resps))
	}
	for i := 0; i < 7; i++ {
		if resps[i]["error"] == nil {
			t.Fatalf("case %d should have errored, got %v", i, resps[i])
		}
		if resps[i]["id"] != nil {
			t.Fatalf("case %d should return id:null, got %v", i, resps[i]["id"])
		}
	}
	if resps[7]["id"] != "ok" || resps[7]["result"] == nil {
		t.Fatalf("final valid ping failed: %v", resps[7])
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 upstream hits during invalid frame tests, got %d", hits.Load())
	}
}

func TestMCPActiveIDCollisionCancellationTimeoutAndEOFDrain(t *testing.T) {
	t.Run("active ID collision returns id:null -32600 and client cancel suppresses reply", func(t *testing.T) {
		srv := startMockMCPServer(t, 400*time.Millisecond, nil)
		defer srv.Close()
		client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0), sanidad.WithCacheTTL(0))

		pr, pw := io.Pipe()
		var outBuf bytes.Buffer
		var outMu sync.Mutex
		sw := &lockedWriter{mu: &outMu, w: &outBuf}

		done := make(chan error, 1)
		go func() {
			done <- serveStdio(context.Background(), client, "0.1.0", pr, sw, serveOptions{
				toolTimeout:     5 * time.Second,
				eofDrainTimeout: 2 * time.Second,
			})
		}()

		writeLine := func(s string) {
			_, _ = io.WriteString(pw, s+"\n")
		}
		writeLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
		writeLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		time.Sleep(30 * time.Millisecond)
		// Start slow tool call with id "req-1"
		writeLine(`{"jsonrpc":"2.0","id":"req-1","method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{}}}`)
		time.Sleep(40 * time.Millisecond)
		// Duplicate active id "req-1" while first is in-flight!
		writeLine(`{"jsonrpc":"2.0","id":"req-1","method":"ping"}`)
		time.Sleep(40 * time.Millisecond)
		// Cancel "req-1" via notifications/cancelled -> no response for "req-1" should be emitted
		writeLine(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"req-1"}}`)
		time.Sleep(40 * time.Millisecond)
		_ = pw.Close()

		if err := <-done; err != nil {
			t.Fatalf("serveStdio error: %v", err)
		}

		outMu.Lock()
		raw := outBuf.String()
		outMu.Unlock()

		if !strings.Contains(raw, "duplicate in-flight request id") {
			t.Fatalf("expected duplicate in-flight request id error, got:\n%s", raw)
		}
		if strings.Contains(raw, `"id":"req-1"`) {
			t.Fatalf("canceled request req-1 must not emit a response, got:\n%s", raw)
		}
	})

	t.Run("deadline timeout emits structured timeout reply", func(t *testing.T) {
		srv := startMockMCPServer(t, 400*time.Millisecond, nil)
		defer srv.Close()
		client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0), sanidad.WithCacheTTL(0))

		in := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{}}}`,
		}, "\n") + "\n"
		var out bytes.Buffer
		err := serveStdio(context.Background(), client, "0.1.0", strings.NewReader(in), &out, serveOptions{
			toolTimeout:     80 * time.Millisecond,
			eofDrainTimeout: 2 * time.Second,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), `\"code\":\"timeout\"`) {
			t.Fatalf("expected structured timeout reply, got:\n%s", out.String())
		}
	})

	t.Run("bounded EOF drain returns error on undelivered accepted tool call", func(t *testing.T) {
		srv := startMockMCPServer(t, 800*time.Millisecond, nil)
		defer srv.Close()
		client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0), sanidad.WithCacheTTL(0))

		in := strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{}}}`,
		}, "\n") + "\n"
		var out bytes.Buffer
		err := serveStdio(context.Background(), client, "0.1.0", strings.NewReader(in), &out, serveOptions{
			toolTimeout:     5 * time.Second,
			eofDrainTimeout: 80 * time.Millisecond,
		})
		if err == nil || !strings.Contains(err.Error(), "EOF drain timed out") {
			t.Fatalf("expected EOF drain timeout error on undelivered tool call, got %v", err)
		}
	})
}

func TestMCPQueueCapsNoEmptyQueueBypassAndLargeValidIngress(t *testing.T) {
	t.Run("outbound byte budget rejects frame larger than queue cap without empty-queue bypass", func(t *testing.T) {
		budget := newByteQueueBudget(256)
		done := make(chan struct{})
		if err := budget.acquire(context.Background(), done, nil, 300); err == nil {
			t.Fatal("expected error when frame exceeds empty queue budget (no empty-queue bypass)")
		}
	})

	t.Run("1 MiB ingress queue handles >1 MiB valid frame via synchronous direct handoff without deadlock", func(t *testing.T) {
		q := newIngressQueue(1 << 20)
		bigLine := bytes.Repeat([]byte("a"), (1<<20)+1024)
		pushed := make(chan bool, 1)
		go func() {
			pushed <- q.push(context.Background(), readEvent{line: bigLine})
			q.closeWriter()
		}()
		ev, ok, canceled := q.pop(context.Background())
		if !ok || canceled || len(ev.line) != len(bigLine) {
			t.Fatalf("unexpected pop result: ok=%v canceled=%v len=%d", ok, canceled, len(ev.line))
		}
		if !<-pushed {
			t.Fatal("expected push to succeed")
		}
	})
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestMCPValidationBoundaries(t *testing.T) {
	nested := func(n int) string {
		return strings.Repeat(`{"a":`, n) + "1" + strings.Repeat("}", n)
	}
	// Root object depth=1, params depth=2, nested(n) adds n object levels.
	lineDepth64 := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":` + nested(62) + `}}`
	lineDepth65 := `{"jsonrpc":"2.0","id":2,"method":"ping","params":{"_meta":` + nested(63) + `}}`

	var hits atomic.Int32
	srv := startMockMCPServer(t, 0, &hits)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	resps, _, err := runBatch(t, client, []string{lineDepth64, lineDepth65})
	if err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if len(resps) != 2 {
		t.Fatalf("expected 2 responses, got %d", len(resps))
	}
	if resps[0]["result"] == nil || resps[0]["error"] != nil {
		t.Fatalf("depth-64 frame must be accepted, got %v", resps[0])
	}
	if resps[1]["error"] == nil || resps[1]["id"] != nil {
		t.Fatalf("depth-65 frame must be rejected with id:null, got %v", resps[1])
	}
	errObj := resps[1]["error"].(map[string]any)
	if !strings.Contains(errObj["message"].(string), "JSON nesting depth exceeded") {
		t.Fatalf("unexpected depth-65 error: %v", errObj)
	}

	if err := validateJSONFrame([]byte(`{"a":1,"\u0061":2}`)); err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Fatalf("escaped duplicate key must be rejected, got %v", err)
	}
	if err := validateJSONFrame([]byte(`{"s":"\uD83D\uDE00"}`)); err != nil {
		t.Fatalf("valid surrogate pair must be accepted, got %v", err)
	}
	var sb strings.Builder
	sb.WriteByte('{')
	for i := 0; i < 260; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`"k`)
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString(`":1`)
	}
	sb.WriteByte('}')
	if err := validateJSONFrame([]byte(sb.String())); err == nil || !strings.Contains(err.Error(), "key count limit exceeded") {
		t.Fatalf("260-key object must be rejected, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 upstream hits, got %d", hits.Load())
	}
}

func TestMCPWireIDAndFrameBoundaries(t *testing.T) {
	srv := startMockMCPServer(t, 0, nil)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	t.Run("wire ID 1024 bytes accepted and 1025 bytes rejected", func(t *testing.T) {
		okID := strings.Repeat("x", 1022) // token length = 1022 + 2 quotes = 1024
		badID := strings.Repeat("x", 1023)
		lines := []string{
			`{"jsonrpc":"2.0","id":"` + okID + `","method":"ping"}`,
			`{"jsonrpc":"2.0","id":"` + badID + `","method":"ping"}`,
		}
		resps, _, err := runBatch(t, client, lines)
		if err != nil {
			t.Fatalf("ServeStdio failed: %v", err)
		}
		if len(resps) != 2 {
			t.Fatalf("expected 2 responses, got %d", len(resps))
		}
		if resps[0]["result"] == nil || resps[0]["id"] != okID {
			t.Fatalf("1024-byte wire ID must be accepted, got id=%v error=%v", resps[0]["id"], resps[0]["error"])
		}
		if resps[1]["error"] == nil || resps[1]["id"] != nil {
			t.Fatalf("1025-byte wire ID must be rejected with id:null, got %v", resps[1])
		}
		if msg := resps[1]["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "id exceeds 1024-byte wire limit") {
			t.Fatalf("unexpected ID-limit error: %q", msg)
		}
	})

	t.Run("exact 2 MiB frame accepted and 2 MiB+1 rejected", func(t *testing.T) {
		base := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
		exact := base + strings.Repeat(" ", maxFrameBytes-len(base))
		if len(exact) != maxFrameBytes {
			t.Fatalf("test setup: len=%d want %d", len(exact), maxFrameBytes)
		}
		var out bytes.Buffer
		err := ServeStdio(context.Background(), client, "0.1.0", strings.NewReader(exact+"\n"), &out)
		if err != nil {
			t.Fatalf("exact 2 MiB frame ServeStdio failed: %v", err)
		}
		var resp map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
			t.Fatalf("invalid response JSON for exact frame: %v (%q)", err, out.String())
		}
		if resp["result"] == nil || resp["error"] != nil {
			t.Fatalf("exact 2 MiB frame must be accepted, got %v", resp)
		}

		over := exact + " "
		out.Reset()
		err = ServeStdio(context.Background(), client, "0.1.0", strings.NewReader(over+"\n"), &out)
		if err != nil {
			t.Fatalf("over-limit frame ServeStdio failed: %v", err)
		}
		resp = nil
		if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &resp); err != nil {
			t.Fatalf("invalid response JSON for over-limit frame: %v (%q)", err, out.String())
		}
		if resp["error"] == nil || resp["id"] != nil {
			t.Fatalf("2 MiB+1 frame must be rejected with id:null, got %v", resp)
		}
		if msg := resp["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "frame exceeds") {
			t.Fatalf("unexpected frame-limit error: %q", msg)
		}
	})
}

type blockingIDWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	blockOn string
	blocked chan struct{}
	release chan struct{}
}

func (w *blockingIDWriter) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.blockOn) {
		select {
		case <-w.blocked:
		default:
			close(w.blocked)
		}
		<-w.release
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func TestMCPActiveIDReservedWhileWriterBlocked(t *testing.T) {
	srv := startMockMCPServer(t, 0, nil)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0), sanidad.WithCacheTTL(0))

	pr, pw := io.Pipe()
	w := &blockingIDWriter{
		blockOn: `"id":"dup"`,
		blocked: make(chan struct{}),
		release: make(chan struct{}),
	}
	done := make(chan error, 1)
	go func() {
		done <- serveStdio(context.Background(), client, "0.1.0", pr, w, serveOptions{
			toolTimeout:     5 * time.Second,
			eofDrainTimeout: 2 * time.Second,
		})
	}()

	writeLine := func(s string) {
		_, _ = io.WriteString(pw, s+"\n")
	}
	writeLine(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	writeLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	time.Sleep(30 * time.Millisecond)
	writeLine(`{"jsonrpc":"2.0","id":"dup","method":"ping"}`)
	select {
	case <-w.blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("writer never reached blocked Write for first dup response")
	}
	writeLine(`{"jsonrpc":"2.0","id":"dup","method":"ping"}`)
	time.Sleep(80 * time.Millisecond)
	close(w.release)
	_ = pw.Close()

	if err := <-done; err != nil {
		t.Fatalf("serveStdio error: %v", err)
	}

	w.mu.Lock()
	raw := w.buf.String()
	w.mu.Unlock()

	var parsed []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid output line %q: %v", line, err)
		}
		parsed = append(parsed, m)
	}
	dupOK := 0
	dupRejected := 0
	for _, m := range parsed {
		if m["id"] == "dup" && m["result"] != nil {
			dupOK++
		}
		if m["id"] == nil && m["error"] != nil {
			if msg, _ := m["error"].(map[string]any)["message"].(string); strings.Contains(msg, "duplicate in-flight request id") {
				dupRejected++
			}
		}
	}
	if dupOK != 1 || dupRejected != 1 {
		t.Fatalf("expected 1 accepted + 1 duplicate-rejected ping, got ok=%d rejected=%d raw=%s", dupOK, dupRejected, raw)
	}
}

func TestMCPPreIOValidationZeroUpstreamHits(t *testing.T) {
	var hits atomic.Int32
	srv := startMockMCPServer(t, 0, &hits)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{"limit":0}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{"query":"---"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"sanidad_get_hospital","arguments":{"codcnh":"abc"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{"bogus":"1"}}}`,
	}
	resps, rawOut, err := runBatch(t, client, lines)
	if err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if len(resps) != 5 {
		t.Fatalf("expected 5 responses, got %d: %s", len(resps), rawOut)
	}
	for i := 1; i < 5; i++ {
		res, ok := resps[i]["result"].(map[string]any)
		if !ok || res["isError"] != true {
			t.Fatalf("response %d must be isError:true validation envelope, got %v", i, resps[i])
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("pre-I/O validation must make 0 upstream hits, got %d", hits.Load())
	}
}

func TestMCPUnknownPlacesAreInvalidParams(t *testing.T) {
	var hits atomic.Int32
	srv := startMockMCPServer(t, 0, &hits)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0))

	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}
	calls := []struct{ tool, args string }{
		{"sanidad_search_hospitals", `{"province":"Atlantis"}`},
		{"sanidad_search_hospitals", `{"municipality":"2807"}`},
		{"sanidad_search_primary_care", `{"ccaa":"Atlantis"}`},
		{"sanidad_list_health_zones", `{"province":"53"}`},
		{"sanidad_search_emergency_care", `{"ccaa":"20"}`},
	}
	for i, c := range calls {
		lines = append(lines, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, i+2, c.tool, c.args))
	}
	check := func(lines []string) {
		t.Helper()
		resps, rawOut, err := runBatch(t, client, lines)
		if err != nil || len(resps) != len(lines)-1 {
			t.Fatalf("err=%v responses=%d: %s", err, len(resps), rawOut)
		}
		for _, r := range resps {
			if r["id"] == float64(1) {
				continue
			}
			rpcErr, ok := r["error"].(map[string]any)
			if !ok || rpcErr["code"] != float64(-32602) {
				t.Errorf("want -32602, got %v", r)
			}
		}
	}
	check(lines)
	if hits.Load() != 0 {
		t.Errorf("place validation made %d upstream requests, want 0", hits.Load())
	}
	check(append(lines[:2:2],
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sanidad_search_primary_care","arguments":{"municipality":"Atlantis"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sanidad_search_emergency_care","arguments":{"municipality":"Atlantis"}}}`))
}

func TestMCPSmallFrameFallback(t *testing.T) {
	srv := startMockMCPServer(t, 0, nil)
	defer srv.Close()
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0), sanidad.WithCacheTTL(0))

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	err := serveStdio(context.Background(), client, "0.1.0", strings.NewReader(in), &out, serveOptions{
		maxResponseFrame: 512,
		toolTimeout:      5 * time.Second,
		eofDrainTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatalf("small-frame fallback must not fail serveStdio: %v", err)
	}
	raw := strings.TrimSpace(out.String())
	lines := strings.Split(raw, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 response lines, got %d: %q", len(lines), raw)
	}
	for _, line := range lines {
		if len(line) > 512 {
			t.Fatalf("response line exceeds 512-byte small frame cap: len=%d", len(line))
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid JSON line under small frame: %v (%q)", err, line)
		}
	}
	if !strings.Contains(raw, "response exceeded 512-byte frame limit") {
		t.Fatalf("expected tools/list frame-limit error fallback, got: %q", raw)
	}
	if !strings.Contains(raw, "response_too_large") {
		t.Fatalf("expected tool call response_too_large fallback, got: %q", raw)
	}
}

func TestMCPC1WireEscaping(t *testing.T) {
	cnhZip := buildMCPTestZip(t, map[string]string{
		"DIRECTORIO DE CENTROS.txt": strings.Join([]string{
			"CCN\tCODCNH\tNombre Centro\tDirección\tTeléfono\tCód. Municipio\tMunicipio\tCód. Provincia\tProvincia\tCód. CCAA\tCCAA\tCódigo Postal\tCAMAS\tCód. Clase de Centro\tClase de Centro\tCód. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail",
			"1531000730\t310121\tHospital \u0085\u009b Test\tCalle 1\t848435000\t310977\tEstella\t31\tNavarra\t15\tNavarra\t31200\t108\tC11\tHospitales Generales\t2\tServicios Autonómicos\tN\t\t\tN\tx@example.es",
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
	client := sanidad.NewClient(sanidad.WithBaseURL(srv.URL), sanidad.WithRetryDelay(0), sanidad.WithCacheTTL(0))

	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sanidad_search_hospitals","arguments":{"ccaa":"15"}}}`,
	}
	resps, rawOut, err := runBatch(t, client, lines)
	if err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	if len(resps) != 2 || resps[1]["result"] == nil {
		t.Fatalf("expected successful tool response, got %d responses: %v", len(resps), resps)
	}
	if strings.ContainsRune(rawOut, '\u0085') || strings.ContainsRune(rawOut, '\u009b') {
		t.Fatalf("raw C1 control leaked on MCP wire: %q", rawOut)
	}
	if !strings.Contains(rawOut, `\u0085`) || !strings.Contains(rawOut, `\u009b`) {
		t.Fatalf("expected C1 controls escaped as \\u00xx on MCP wire: %q", rawOut)
	}
}
