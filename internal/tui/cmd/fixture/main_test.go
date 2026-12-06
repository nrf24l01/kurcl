package main

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Technik12345/kurcl/internal/tui/components"
	"github.com/charmbracelet/x/ansi"
)

func buildFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping process build in -short")
	}
	bin := t.TempDir() + "/fixture"
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// TestFixtureRendersRealModel proves the fixture binary drives the actual root
// model (Update/View), not a static view, and labels itself as a fixture.
func TestFixtureRendersRealModel(t *testing.T) {
	bin := buildFixture(t)
	out, err := exec.Command(bin, "--render-once", "--fixture-id", "F01",
		"--screen", "overview", "--theme", "none", "--width", "80", "--height", "24").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	text := ansi.Strip(string(out))
	if !strings.Contains(text, "TEST FIXTURE") {
		t.Fatalf("fixture banner missing:\n%s", text)
	}
	if !strings.Contains(text, "KURCL") || !strings.Contains(text, "CONNECTED") {
		t.Fatalf("fixture did not render the real shell:\n%s", text)
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) != 24 {
		t.Fatalf("rendered %d lines, want 24", len(lines))
	}
	for _, line := range lines {
		if components.CellWidth(line) > 80 {
			t.Fatalf("line exceeds 80 cells: %q", line)
		}
	}
}

func TestFixtureScreensAndSizes(t *testing.T) {
	bin := buildFixture(t)
	for _, screen := range []string{"overview", "nodes", "subscriptions", "add-form", "logs", "settings-diagnostics"} {
		for _, size := range []struct{ w, h int }{{60, 18}, {100, 30}, {120, 40}, {40, 12}} {
			out, err := exec.Command(bin, "--render-once", "--fixture-id", "F01",
				"--screen", screen, "--theme", "dark",
				"--width", itoa(size.w), "--height", itoa(size.h)).CombinedOutput()
			if err != nil {
				t.Fatalf("%s %dx%d: %v\n%s", screen, size.w, size.h, err, out)
			}
			text := ansi.Strip(string(out))
			if !strings.Contains(text, "TEST FIXTURE") {
				t.Fatalf("%s %dx%d: banner missing", screen, size.w, size.h)
			}
			lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
			if len(lines) != size.h {
				t.Fatalf("%s %dx%d: %d lines", screen, size.w, size.h, len(lines))
			}
		}
	}
}

func TestUnknownFixtureIDFails(t *testing.T) {
	bin := buildFixture(t)
	out, err := exec.Command(bin, "--render-once", "--fixture-id", "F99", "--width", "80", "--height", "24").CombinedOutput()
	if err == nil {
		t.Fatalf("unknown fixture id succeeded:\n%s", out)
	}
	if !strings.Contains(string(out), "unknown id") {
		t.Fatalf("unexpected error: %s", out)
	}
}

func TestNonZeroSeedRejected(t *testing.T) {
	bin := buildFixture(t)
	out, err := exec.Command(bin, "--render-once", "--fixture-id", "F01", "--seed", "3").CombinedOutput()
	if err == nil {
		t.Fatalf("non-zero seed accepted:\n%s", out)
	}
	if !strings.Contains(string(out), "seed must be 0") {
		t.Fatalf("unexpected error: %s", out)
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	return string(b)
}

// TestFixtureF15ShowsMaskedURLValidation proves the F15 script reaches the real
// add form's URL field (not the name field) and that the invalid value stays
// masked and is never submitted.
func TestFixtureF15ShowsMaskedURLValidation(t *testing.T) {
	bin := buildFixture(t)
	out, err := exec.Command(bin, "--render-once", "--fixture-id", "F15",
		"--screen", "add-form", "--theme", "none", "--width", "100", "--height", "30").CombinedOutput()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	text := ansi.Strip(string(out))
	if !strings.Contains(text, "Add subscription") {
		t.Fatalf("add form not open:\n%s", text)
	}
	if strings.Contains(text, "not-a-url") {
		t.Fatalf("invalid URL was rendered unmasked:\n%s", text)
	}
	if !strings.Contains(text, "*********") {
		t.Fatalf("URL field is not masked:\n%s", text)
	}
	// The value must be in the URL field, not the name field.
	nameIdx := strings.Index(text, "Display name")
	urlIdx := strings.Index(text, "Source URL")
	maskIdx := strings.Index(text, "*********")
	if nameIdx < 0 || urlIdx < 0 || maskIdx < 0 || maskIdx < urlIdx || urlIdx < nameIdx {
		t.Fatalf("masked value is not under the URL field (name=%d url=%d mask=%d):\n%s", nameIdx, urlIdx, maskIdx, text)
	}
}
