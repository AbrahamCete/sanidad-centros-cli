package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/AbrahamCete/sanidad-centros-cli/internal/sanidad"
)

// App wires dependencies for CLI command execution.
type App struct {
	Version string
	Client  *sanidad.Client
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	RunMCP  func(ctx context.Context, client *sanidad.Client, stdin io.Reader, stdout io.Writer) error
}

// Run executes the CLI command and returns a stable exit code (0/1/2/3).
func (a *App) Run(ctx context.Context, args []string) int {
	if a.Client == nil {
		a.Client = sanidad.NewClient()
	}
	if a.Version == "" {
		a.Version = "dev"
	}

	if len(args) == 0 {
		if err := writeContext(ctx, a.Stdout, []byte(rootUsage())); err != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
		}
		return ExitOK
	}

	for _, arg := range args {
		if sanidad.HasControlChars(arg) {
			return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), &sanidad.ValidationError{Message: "arguments must not contain control or formatting characters"})
		}
	}

	cmd := args[0]
	rest := args[1:]

	switch cmd {
	case "-h", "--help":
		if len(rest) > 0 {
			return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), &sanidad.ValidationError{Message: "unexpected arguments after --help; use 'sanidad-centros help [command]'"})
		}
		if err := writeContext(ctx, a.Stdout, []byte(rootUsage())); err != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
		}
		return ExitOK

	case "help":
		return a.runHelp(ctx, rest)

	case "version", "--version":
		return a.runVersion(ctx, rest)

	case "datasets":
		return a.runDatasets(ctx, rest)

	case "hospitals":
		return a.runHospitals(ctx, rest)

	case "hospital":
		return a.runHospitalDetail(ctx, rest)

	case "primary":
		return a.runPrimaryCare(ctx, rest)

	case "zones":
		return a.runHealthZones(ctx, rest)

	case "emergency":
		return a.runEmergency(ctx, rest)

	case "mcp":
		return a.runMCP(ctx, rest)

	default:
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), &sanidad.ValidationError{
			Message: fmt.Sprintf("unknown command %q; run 'sanidad-centros help' for usage", sanitizeText(cmd)),
		})
	}
}

type flagSpec struct {
	isBool bool
}

type parsedFlags struct {
	values     map[string]string
	boolValues map[string]bool
	seen       map[string]bool
	positional []string
	wantHelp   bool
}

func parseStrictFlags(args []string, specs map[string]flagSpec) (*parsedFlags, error) {
	pf := &parsedFlags{
		values:     make(map[string]string),
		boolValues: make(map[string]bool),
		seen:       make(map[string]bool),
	}
	endOfFlags := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !endOfFlags && a == "--" {
			endOfFlags = true
			continue
		}
		if endOfFlags || !strings.HasPrefix(a, "-") || a == "-" {
			pf.positional = append(pf.positional, a)
			continue
		}
		if a == "-h" || a == "--help" {
			pf.wantHelp = true
			continue
		}
		if !strings.HasPrefix(a, "--") {
			return nil, &sanidad.ValidationError{Message: fmt.Sprintf("unknown flag %q", sanitizeText(a))}
		}

		name := a[2:]
		var val string
		hasEq := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			val = name[eq+1:]
			name = name[:eq]
			hasEq = true
		}

		spec, ok := specs[name]
		if !ok {
			return nil, &sanidad.ValidationError{Message: fmt.Sprintf("unknown flag --%s", sanitizeText(name))}
		}
		if pf.seen[name] {
			return nil, &sanidad.ValidationError{Message: fmt.Sprintf("flag --%s must not be repeated", name)}
		}
		pf.seen[name] = true

		if spec.isBool {
			if !hasEq {
				pf.boolValues[name] = true
				continue
			}
			b, err := strconv.ParseBool(val)
			if err != nil {
				return nil, &sanidad.ValidationError{Message: fmt.Sprintf("flag --%s expects a boolean value (true or false)", name)}
			}
			pf.boolValues[name] = b
			continue
		}

		if !hasEq {
			if i+1 >= len(args) {
				return nil, &sanidad.ValidationError{Message: fmt.Sprintf("flag --%s requires a value", name)}
			}
			i++
			val = args[i]
		}
		if strings.TrimSpace(val) == "" {
			return nil, &sanidad.ValidationError{Message: fmt.Sprintf("flag --%s must not be empty", name)}
		}
		pf.values[name] = val
	}
	return pf, nil
}

func (a *App) runHelp(ctx context.Context, args []string) int {
	if len(args) == 0 {
		if err := writeContext(ctx, a.Stdout, []byte(rootUsage())); err != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
		}
		return ExitOK
	}
	if len(args) > 1 {
		return WriteError(ctx, a.Stderr, false, &sanidad.ValidationError{Message: "help accepts at most one command name"})
	}
	text, ok := commandUsage(args[0])
	if !ok {
		return WriteError(ctx, a.Stderr, false, &sanidad.ValidationError{Message: fmt.Sprintf("unknown help topic %q", sanitizeText(args[0]))})
	}
	if err := writeContext(ctx, a.Stdout, []byte(text)); err != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", err))
	}
	return ExitOK
}

func (a *App) runVersion(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"human": {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("version")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, pf.boolValues["human"], &sanidad.ValidationError{Message: "version accepts no positional arguments"})
	}
	if pf.boolValues["human"] {
		if werr := writeContext(ctx, a.Stdout, []byte(fmt.Sprintf("sanidad-centros %s\n", sanitizeText(a.Version)))); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	payload := map[string]string{
		"name":    "sanidad-centros",
		"version": a.Version,
	}
	if werr := writeJSON(ctx, a.Stdout, payload); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runDatasets(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"human": {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("datasets")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, pf.boolValues["human"], &sanidad.ValidationError{Message: "datasets accepts no positional arguments"})
	}
	res := a.Client.ListDatasets()
	if pf.boolValues["human"] {
		if werr := renderDatasetsHuman(ctx, a.Stdout, res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func parseLimitOffsetFlags(pf *parsedFlags) (int, int, error) {
	limit := sanidad.DefaultLimit
	if pf.seen["limit"] {
		v, err := sanidad.ParseStrictBase10Int(pf.values["limit"])
		if err != nil {
			return 0, 0, &sanidad.ValidationError{Message: "flag --limit must be a non-negative integer"}
		}
		limit = v
	}
	offset := 0
	if pf.seen["offset"] {
		v, err := sanidad.ParseStrictBase10Int(pf.values["offset"])
		if err != nil {
			return 0, 0, &sanidad.ValidationError{Message: "flag --offset must be a non-negative integer"}
		}
		offset = v
	}
	return limit, offset, nil
}

func (a *App) runHospitals(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"ccaa":         {},
		"province":     {},
		"municipality": {},
		"class":        {},
		"dependency":   {},
		"min-beds":     {},
		"query":        {},
		"limit":        {},
		"offset":       {},
		"human":        {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("hospitals")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	human := pf.boolValues["human"]
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, human, &sanidad.ValidationError{Message: "hospitals accepts flags only (no positional arguments)"})
	}
	limit, offset, err := parseLimitOffsetFlags(pf)
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	var minBeds *int
	if pf.seen["min-beds"] {
		v, perr := sanidad.ParseStrictBase10Int(pf.values["min-beds"])
		if perr != nil {
			return WriteError(ctx, a.Stderr, human, &sanidad.ValidationError{Message: "flag --min-beds must be a non-negative integer"})
		}
		minBeds = &v
	}

	res, err := a.Client.SearchHospitals(ctx, sanidad.HospitalSearchFilter{
		CCAA:         pf.values["ccaa"],
		Province:     pf.values["province"],
		Municipality: pf.values["municipality"],
		Class:        pf.values["class"],
		Dependency:   pf.values["dependency"],
		MinBeds:      minBeds,
		Query:        pf.values["query"],
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	if human {
		if werr := renderHospitalsHuman(ctx, a.Stdout, res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runHospitalDetail(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"human": {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("hospital")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	human := pf.boolValues["human"]
	if len(pf.positional) != 1 {
		return WriteError(ctx, a.Stderr, human, &sanidad.ValidationError{Message: "hospital requires exactly one positional argument: <codcnh>"})
	}
	res, err := a.Client.GetHospital(ctx, pf.positional[0])
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	if human {
		if werr := renderHospitalDetailHuman(ctx, a.Stdout, res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runPrimaryCare(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"ccaa":         {},
		"province":     {},
		"municipality": {},
		"area":         {},
		"zone":         {},
		"type":         {},
		"teaching":     {isBool: true},
		"query":        {},
		"limit":        {},
		"offset":       {},
		"human":        {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("primary")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	human := pf.boolValues["human"]
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, human, &sanidad.ValidationError{Message: "primary accepts flags only (no positional arguments)"})
	}
	limit, offset, err := parseLimitOffsetFlags(pf)
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	var teaching *bool
	if pf.seen["teaching"] {
		v := pf.boolValues["teaching"]
		teaching = &v
	}

	res, err := a.Client.SearchPrimaryCare(ctx, sanidad.PrimaryCareFilter{
		CCAA:         pf.values["ccaa"],
		Province:     pf.values["province"],
		Municipality: pf.values["municipality"],
		Area:         pf.values["area"],
		Zone:         pf.values["zone"],
		Type:         pf.values["type"],
		Teaching:     teaching,
		Query:        pf.values["query"],
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	if human {
		if werr := renderPrimaryCareHuman(ctx, a.Stdout, res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runHealthZones(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"ccaa":     {},
		"province": {},
		"area":     {},
		"query":    {},
		"limit":    {},
		"offset":   {},
		"human":    {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("zones")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	human := pf.boolValues["human"]
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, human, &sanidad.ValidationError{Message: "zones accepts flags only (no positional arguments)"})
	}
	limit, offset, err := parseLimitOffsetFlags(pf)
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}

	res, err := a.Client.ListHealthZones(ctx, sanidad.HealthZonesFilter{
		CCAA:     pf.values["ccaa"],
		Province: pf.values["province"],
		Area:     pf.values["area"],
		Query:    pf.values["query"],
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	if human {
		if werr := renderHealthZonesHuman(ctx, a.Stdout, res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runEmergency(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{
		"ccaa":         {},
		"province":     {},
		"municipality": {},
		"type":         {},
		"query":        {},
		"limit":        {},
		"offset":       {},
		"human":        {isBool: true},
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, EffectiveHumanFlag(args), err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("emergency")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	human := pf.boolValues["human"]
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, human, &sanidad.ValidationError{Message: "emergency accepts flags only (no positional arguments)"})
	}
	limit, offset, err := parseLimitOffsetFlags(pf)
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}

	res, err := a.Client.SearchEmergencyCare(ctx, sanidad.EmergencyDevicesFilter{
		CCAA:         pf.values["ccaa"],
		Province:     pf.values["province"],
		Municipality: pf.values["municipality"],
		Type:         pf.values["type"],
		Query:        pf.values["query"],
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		return WriteError(ctx, a.Stderr, human, err)
	}
	if human {
		if werr := renderEmergencyHuman(ctx, a.Stdout, res); werr != nil {
			return WriteError(ctx, a.Stderr, true, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if werr := writeJSON(ctx, a.Stdout, res); werr != nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
	}
	return ExitOK
}

func (a *App) runMCP(ctx context.Context, args []string) int {
	pf, err := parseStrictFlags(args, map[string]flagSpec{})
	if err != nil {
		return WriteError(ctx, a.Stderr, false, err)
	}
	if pf.wantHelp {
		text, _ := commandUsage("mcp")
		if werr := writeContext(ctx, a.Stdout, []byte(text)); werr != nil {
			return WriteError(ctx, a.Stderr, false, fmt.Errorf("failed writing output: %w", werr))
		}
		return ExitOK
	}
	if len(pf.positional) > 0 {
		return WriteError(ctx, a.Stderr, false, &sanidad.ValidationError{Message: "mcp accepts no positional arguments"})
	}
	if a.RunMCP == nil {
		return WriteError(ctx, a.Stderr, false, fmt.Errorf("MCP server runner is not configured"))
	}
	if err := a.RunMCP(ctx, a.Client, a.Stdin, a.Stdout); err != nil {
		return WriteError(ctx, a.Stderr, false, err)
	}
	return ExitOK
}

func rootUsage() string {
	return `sanidad-centros - Read-only CLI and MCP server for Spain's Ministry of Health healthcare directories

Usage:
  sanidad-centros <command> [flags]

Commands:
  hospitals       Search Spain's National Hospital Catalog (CNH 2024)
  hospital <id>   Show full details for a hospital by CODCNH (with equipment structure)
  primary         Search Primary Care Centers (SIAP AP 2026)
  zones           List Basic Health Zones (SIAP AP 2026)
  emergency       Search out-of-hospital Emergency Care Devices (DUE 2025)
  datasets        Show official Ministry of Health microdata snapshots and source URLs
  mcp             Run the hardened read-only MCP server over stdio
  version         Print version information (JSON by default, --human for text)
  help [command]  Show help for a command

Environment:
  HTTPS_PROXY / HTTP_PROXY    Standard proxy variables honored for upstream traffic
  SANIDAD_CENTROS_BASE_URL    Loopback-only base URL override for local testing (localhost, 127.0.0.1, ::1)

Exit codes:
  0  Success
  1  Upstream, network, ZIP/schema, or output error
  2  Validation, flag, or configuration error
  3  Not found
`
}

func commandUsage(cmd string) (string, bool) {
	switch cmd {
	case "hospitals":
		return `Usage: sanidad-centros hospitals [flags]

Search Spain's National Hospital Catalog (CNH 2024, 848 hospitals).

Flags:
  --ccaa <code|name>          Filter by CCAA code (01..19) or name (e.g., Euskadi, Catalunya)
  --province <code|name>      Filter by province code (01..52) or name (e.g., "A Coruña", Vizcaya)
  --municipality <code|name>  Filter by full name, 5-digit INE code (28079), or 6-digit Ministry code (280796)
  --class <code|name>         Filter by hospital class (e.g., C11, Generales)
  --dependency <code|name>    Filter by functional dependency (e.g., Privados)
  --min-beds <N>              Minimum bed count (excludes rows with missing bed counts with warning)
  --query <text>              Accent/case-insensitive search across name, complex, municipality, address, CODCNH, CCN
  --limit <N>                 Maximum rows to return (default 50, 0 for all up to 15000)
  --offset <N>                Pagination offset (default 0)
  --human                     Format output as a sanitized human-readable table
`, true
	case "hospital":
		return `Usage: sanidad-centros hospital [--human] [--] <codcnh>

Show full details for one hospital in CNH 2024 by CODCNH, enriched with
ESTRUCTURA FUNCIONAL.txt (teaching accreditation, agreements, equipment counts).

Flags:
  --human                     Format output as sanitized human-readable text
`, true
	case "primary":
		return `Usage: sanidad-centros primary [flags]

Search Spain's Primary Care Centers Catalog (SIAP AP 2026, 13,053 centers).

Flags:
  --ccaa <code|name>          Filter by CCAA code (01..19) or name; code 18 groups Ceuta and Melilla
  --province <code|name>      Filter by province code (01..52) or name (e.g., "A Coruña", Vizcaya)
  --municipality <code|name>  Filter by full name, 5-digit INE code (28079), or 6-digit Ministry code
                              (280796); falls back to an exact locality name with a warning
  --area <code|name>          Filter by health area code or name
  --zone <code|name>          Filter by basic health zone code or name
  --type <code|name>          Filter by center type (1=Centro Salud, 2=Consultorio Local)
  --teaching[=true|false]     Filter by teaching accreditation status
  --query <text>              Accent/case-insensitive search across name, locality, address, zone, area, CCN, ID
  --limit <N>                 Maximum rows to return (default 50, 0 for all up to 15000)
  --offset <N>                Pagination offset (default 0)
  --human                     Format output as a sanitized human-readable table
`, true
	case "zones":
		return `Usage: sanidad-centros zones [flags]

List Basic Health Zones (SIAP AP 2026, 2,769 zones across 222 health areas).

Flags:
  --ccaa <code|name>          Filter by CCAA code (01..19) or name; code 18 groups Ceuta and Melilla
  --province <code|name>      Filter by province code (01..52) or name (e.g., "A Coruña", Vizcaya)
  --area <code|name>          Filter by health area code or name
  --query <text>              Accent/case-insensitive search across zone, health area, province, CCAA
  --limit <N>                 Maximum rows to return (default 50, 0 for all up to 15000)
  --offset <N>                Pagination offset (default 0)
  --human                     Format output as a sanitized human-readable table
`, true
	case "emergency":
		return `Usage: sanidad-centros emergency [flags]

Search out-of-hospital Emergency Care Devices (DUE 2025, 2,101 devices).

Flags:
  --ccaa <code|name>          Filter by CCAA code (01..19) or name; code 18 groups Ceuta and Melilla
  --province <code|name>      Filter by province code (01..52) or name (e.g., "A Coruña", Vizcaya)
  --municipality <code|name>  Filter by full name, 5-digit INE code (28079), or 6-digit Ministry code
                              (280796); falls back to an exact locality name with a warning
  --type <text>               Filter by device type (e.g., PAC, SUAP, CAC, SAR, CUAP)
  --query <text>              Accent/case-insensitive search across name, locality, address, schedule, type, ID
  --limit <N>                 Maximum rows to return (default 50, 0 for all up to 15000)
  --offset <N>                Pagination offset (default 0)
  --human                     Format output as a sanitized human-readable table
`, true
	case "datasets":
		return `Usage: sanidad-centros datasets [--human]

Show local catalog metadata for the official Ministry of Health ZIP snapshots
supported by this CLI (no network requests, no disk writes).

Flags:
  --human                     Format output as sanitized human-readable text
`, true
	case "mcp":
		return `Usage: sanidad-centros mcp

Start the strictly read-only MCP JSON-RPC 2.0 server over stdin/stdout.
`, true
	case "version":
		return `Usage: sanidad-centros version [--human]

Print CLI version information (JSON by default, plain text with --human).
`, true
	case "help":
		return rootUsage(), true
	default:
		return "", false
	}
}
