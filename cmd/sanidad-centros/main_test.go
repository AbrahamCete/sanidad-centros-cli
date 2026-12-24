package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildTestBinary(t *testing.T) string {
	t.Helper()
	name := "sanidad-centros"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", out, ".")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(b))
	}
	return out
}

func errorAsExit(err error, target **exec.ExitError) bool {
	return errors.As(err, target)
}

func TestMainBinaryCLIAndEnvValidation(t *testing.T) {
	bin := buildTestBinary(t)

	t.Run("version outputs valid JSON", func(t *testing.T) {
		cmd := exec.Command(bin, "version")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("version failed: %v", err)
		}
		if !strings.Contains(string(out), `"sanidad-centros"`) {
			t.Fatalf("unexpected version output: %s", string(out))
		}
	})

	t.Run("explicit blank SANIDAD_CENTROS_BASE_URL fails closed exit 2", func(t *testing.T) {
		cmd := exec.Command(bin, "datasets")
		cmd.Env = append(os.Environ(), "SANIDAD_CENTROS_BASE_URL=   ")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit 2 on blank SANIDAD_CENTROS_BASE_URL, got err=%v stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stderr.String(), `"validation_error"`) {
			t.Fatalf("expected JSON validation_error envelope, got %s", stderr.String())
		}
	})

	t.Run("non-loopback SANIDAD_CENTROS_BASE_URL fails closed exit 2", func(t *testing.T) {
		cmd := exec.Command(bin, "datasets", "--human")
		cmd.Env = append(os.Environ(), "SANIDAD_CENTROS_BASE_URL=https://evil.example.com")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if !errorAsExit(err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("expected exit 2 on non-loopback SANIDAD_CENTROS_BASE_URL, got err=%v stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stderr.String(), "Error [validation_error]") {
			t.Fatalf("expected human error text, got %s", stderr.String())
		}
	})
}
