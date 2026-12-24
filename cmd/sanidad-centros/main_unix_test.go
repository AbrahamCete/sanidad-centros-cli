//go:build unix

package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AbrahamCete/sanidad-centros-cli/internal/sanidad"
)

func buildLargeCNHZip(t *testing.T) []byte {
	t.Helper()
	var sb strings.Builder
	// Write the CNH header in ISO-8859-1 (Latin-1), matching real sanidad.gob.es snapshots.
	sb.WriteString("CCN\tCODCNH\tNombre Centro\tDirecci\xf3n\tTel\xe9fono\tC\xf3d. Municipio\tMunicipio\tC\xf3d. Provincia\tProvincia\tC\xf3d. CCAA\tCCAA\tC\xf3digo Postal\tCAMAS\tC\xf3d. Clase de Centro\tClase de Centro\tC\xf3d. Dep. Funcional\tDependencia Funcional\tForma parte Complejo\tCODIDCOM\tNombre del Complejo\tALTA\tEmail\r\n")
	longAddr := strings.Repeat("Avenida Hospital Universitario de Espana ", 12)
	for i := 1; i <= 300; i++ {
		sb.WriteString("1531000730\t")
		sb.WriteString(fmt.Sprintf("10%04d", i))
		sb.WriteString("\tHospital Test ")
		sb.WriteString(longAddr)
		sb.WriteString("\t")
		sb.WriteString(longAddr)
		sb.WriteString("\t948000000\t310977\tEstella\t31\tNavarra\t15\tNavarra\t31200\t120\tC11\tHospitales Generales\t2\tServicios Autonomicos\tN\t\t\tN\ttest@navarra.es\r\n")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("DIRECTORIO DE CENTROS.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(sb.String()))
	_ = zw.Close()
	return buf.Bytes()
}

func TestMainSIGPIPEExitsOneAndSIGTERMUnblocksStalledPipes(t *testing.T) {
	bin := buildTestBinary(t)

	t.Run("closed stdout pipe exits 1 instead of SIGPIPE", func(t *testing.T) {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		_ = r.Close()
		defer w.Close()

		cmd := exec.Command(bin, "version")
		cmd.Stdout = w
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err = cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) {
			t.Fatalf("expected ExitError on closed stdout pipe, got %v", err)
		}
		ws := exitErr.Sys().(syscall.WaitStatus)
		if ws.Signaled() {
			t.Fatalf("process died by signal %v instead of exiting 1 via EPIPE", ws.Signal())
		}
		if exitErr.ExitCode() != 1 {
			t.Fatalf("expected exit code 1, got %d (stderr=%s)", exitErr.ExitCode(), stderr.String())
		}
		if !strings.Contains(stderr.String(), `"error"`) {
			t.Fatalf("expected JSON error envelope on stderr, got %q", stderr.String())
		}
	})

	t.Run("SIGTERM terminates CLI promptly when stdout pipe is full and unread", func(t *testing.T) {
		payload := buildLargeCNHZip(t)
		served := make(chan struct{})
		var servedOnce sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == sanidad.PathCNH2024 {
				_, _ = w.Write(payload)
				servedOnce.Do(func() { close(served) })
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		defer pr.Close()

		// Pre-fill the stdout pipe buffer so the very first write from the child deterministically stalls.
		fd := int(pw.Fd())
		if err := syscall.SetNonblock(fd, true); err != nil {
			_ = pw.Close()
			t.Fatalf("SetNonblock: %v", err)
		}
		chunk := bytes.Repeat([]byte("Y"), 4096)
		for {
			_, werr := syscall.Write(fd, chunk)
			if werr != nil {
				break
			}
		}
		if err := syscall.SetNonblock(fd, false); err != nil {
			_ = pw.Close()
			t.Fatalf("SetNonblock(false): %v", err)
		}

		cmd := exec.Command(bin, "hospitals", "--limit", "0")
		cmd.Env = append(os.Environ(), "SANIDAD_CENTROS_BASE_URL="+srv.URL)
		cmd.Stdout = pw
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			_ = pw.Close()
			t.Fatalf("cmd.Start: %v", err)
		}
		_ = pw.Close()

		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		select {
		case <-served:
		case earlyErr := <-done:
			t.Fatalf("process exited before fetching ZIP: err=%v stderr=%s", earlyErr, stderr.String())
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatal("child never fetched ZIP payload from loopback server")
		}
		time.Sleep(100 * time.Millisecond)

		select {
		case earlyErr := <-done:
			t.Fatalf("process exited before SIGTERM (stdout pipe was not stalled): err=%v stderr=%s", earlyErr, stderr.String())
		default:
		}

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signal SIGTERM: %v", err)
		}

		select {
		case waitErr := <-done:
			var exitErr *exec.ExitError
			if !errorAsExit(waitErr, &exitErr) {
				t.Fatalf("expected non-zero ExitError after SIGTERM on stalled stdout, got %v", waitErr)
			}
		case <-time.After(1500 * time.Millisecond):
			_ = cmd.Process.Kill()
			t.Fatal("CLI process hung on SIGTERM while stdout pipe was full and unread")
		}
	})

	t.Run("SIGTERM terminates CLI promptly when stderr pipe is full and unread", func(t *testing.T) {
		pr, pw, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe: %v", err)
		}
		defer pr.Close()

		fd := int(pw.Fd())
		if err := syscall.SetNonblock(fd, true); err != nil {
			_ = pw.Close()
			t.Fatalf("SetNonblock: %v", err)
		}
		chunk := bytes.Repeat([]byte("X"), 4096)
		for {
			_, werr := syscall.Write(fd, chunk)
			if werr != nil {
				break
			}
		}
		if err := syscall.SetNonblock(fd, false); err != nil {
			_ = pw.Close()
			t.Fatalf("SetNonblock(false): %v", err)
		}

		cmd := exec.Command(bin, "unknowncmd")
		cmd.Stderr = pw
		if err := cmd.Start(); err != nil {
			_ = pw.Close()
			t.Fatalf("cmd.Start: %v", err)
		}
		_ = pw.Close()

		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		time.Sleep(100 * time.Millisecond)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signal SIGTERM: %v", err)
		}

		select {
		case waitErr := <-done:
			var exitErr *exec.ExitError
			if !errorAsExit(waitErr, &exitErr) {
				t.Fatalf("expected non-zero ExitError after SIGTERM on stalled stderr, got %v", waitErr)
			}
		case <-time.After(1500 * time.Millisecond):
			_ = cmd.Process.Kill()
			t.Fatal("CLI process hung on SIGTERM while stderr pipe was full and unread")
		}
	})
}
