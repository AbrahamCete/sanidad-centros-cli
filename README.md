# sanidad-centros-cli

Standalone, zero-dependency Go 1.24 CLI and hardened read-only stdio MCP server for Spain's
Ministry of Health (`sanidad.gob.es`) official national healthcare center catalogs:

- **National Hospital Catalog (CNH 2024)** — 848 hospitals (`DIRECTORIO DE CENTROS.txt`) and functional structure / high-technology equipment (`ESTRUCTURA FUNCIONAL.txt`).
- **Primary Care Centers Catalog (SIAP AP 2026)** — 13,053 primary care centers, 2,769 basic health zones, 222 health areas, and teaching accreditations.
- **Emergency Care Devices Catalog (DUE 2025)** — 2,101 out-of-hospital emergency care devices (`PAC`, `SUAP`, `CAC`, `SAR`, `CUAP`, etc.) with schedules.

## Features

- **Zero external dependencies**: Go 1.24 standard library only (`CGO_ENABLED=0`, embedded `time/tzdata`, zero `require` lines in `go.mod`).
- **Strictly read-only**: performs keyless HTTP `GET` requests only; performs zero disk writes (no file download command in CLI or MCP), stores no cookies or sessions, and installs no background services.
- **Exact ISO-8859-1 decoding**: converts Ministry of Health Latin-1 ZIP+TSV/CSV microdata directly to UTF-8 without external dependencies.
- **Data honesty**: missing, blank, or `"DC"` (complex-aggregated) numeric fields remain omitted/`null` rather than fabricated as `0`; skipped malformed rows and missing-field exclusions are explicitly reported in `warnings`.
- **JSON-first CLI with sanitized `--human` mode**: structured JSON by default, ANSI/C1/BiDi-sanitized tables with `--human`, and stable exit codes (`0/1/2/3`).
- **Hardened stdio MCP server (`sanidad-centros mcp`)**: 5 read-only tools with explicit MCP annotations, strict 3-phase handshake, symmetric 2 MiB frame caps, bounded queues, universal active request-ID reservation, and pre-I/O argument validation.

## Installation

Build from source (Go 1.24+):

```bash
CGO_ENABLED=0 go build -o sanidad-centros ./cmd/sanidad-centros
```

Prebuilt `linux`, `darwin`, and `windows` (`amd64`/`arm64`) binaries are published via GoReleaser.

## CLI Usage

```bash
# Search hospitals (CNH 2024)
sanidad-centros hospitals --ccaa 15 --min-beds 100
sanidad-centros hospitals --province Navarra --human

# Get full details for a hospital by CODCNH (includes equipment structure)
sanidad-centros hospital 310121
sanidad-centros hospital 310121 --human

# Search primary care centers (SIAP AP 2026)
sanidad-centros primary --municipality Requena --teaching=true
sanidad-centros primary --ccaa 10 --type 1 --limit 20 --human

# List basic health zones (SIAP AP 2026)
sanidad-centros zones --province 04 --human

# Search out-of-hospital emergency care devices (DUE 2025)
sanidad-centros emergency --province Almeria --type SUAP --human

# Show local metadata for supported official ZIP snapshots (no network I/O)
sanidad-centros datasets --human

# Version and help
sanidad-centros version
sanidad-centros help hospitals
```

### Exit Codes

| Code | Meaning |
|---:|---|
| `0` | Success |
| `1` | Upstream, network, ZIP/schema, or output write error |
| `2` | Validation, flag, or configuration error |
| `3` | Resource or record not found |

## MCP Server (`sanidad-centros mcp`)

Configure your MCP client to launch the binary over stdio:

```json
{
  "command": "sanidad-centros",
  "args": ["mcp"]
}
```

Exposed read-only tools (all marked `readOnlyHint: true`, `destructiveHint: false`, `idempotentHint: true`, `openWorldHint: true`):

- `sanidad_search_hospitals` — Search CNH 2024 hospitals by CCAA, province, municipality, class, dependency, minimum beds, or free text.
- `sanidad_get_hospital` — Fetch full CNH 2024 hospital details and functional structure by `codcnh`.
- `sanidad_search_primary_care` — Search SIAP AP 2026 primary care centers by geography, area, zone, center type, teaching accreditation, or free text.
- `sanidad_list_health_zones` — List SIAP AP 2026 basic health zones with center counts.
- `sanidad_search_emergency_care` — Search DUE 2025 out-of-hospital emergency care devices by geography, type, or free text.

## Data Sources, Snapshot Scope, and Legal Notice

All data is fetched directly from Spain's Ministry of Health official microdata repository (`https://www.sanidad.gob.es/estadEstudios/estadisticas/microdatos/`):

- `CatalogoNacionalHospitales/CNH_2024.zip` (CNH 2024 snapshot)
- `CatalogoNacionalHospitales/metadatos_2024.zip` (CNH 2024 reference metadata)
- `CatCentrosAP/2026_C__Catalogo_de_Centros_AP_txt.zip` (SIAP AP 2026 snapshot)
- `CatDUE/2025_C__Catalogo_de_disp_urg_txt.zip` (DUE 2025 snapshot)

**Limitations and attribution**:
- These catalogs are **annual snapshots**, not live real-time feeds.
- No explicit SPDX license file is included inside the upstream ZIP archives; reuse of the underlying public microdata is subject to Spain's Ministry of Health legal notice (`https://www.sanidad.gob.es/avisoLegal/home.htm`).
- In SIAP (Primary Care and Emergency Care) catalogs, Ceuta and Melilla are grouped under CCAA code `18` (`CEUTA y MELILLA (INGESA)`); filter by `--province 51` (Ceuta) or `--province 52` (Melilla) to separate them.

## Network, Caching, and Security

- Standard `HTTPS_PROXY` and `HTTP_PROXY` environment variables are honored for upstream requests to `www.sanidad.gob.es`.
- `SANIDAD_CENTROS_BASE_URL` is restricted strictly to loopback origins (`localhost`, `127.0.0.1`, `[::1]`) for local testing, disables proxies, enforces a loopback-only dialer, and fails closed (exit `2`) when explicitly set to a blank or non-loopback value.
- Bounded in-process ZIP cache: 30-minute TTL, max 8 entries, 16 MiB cap, with in-flight request coalescing (never caches errors or canceled requests).
- Strict ZIP-bomb and transport guards: 16 MiB compressed cap, max 64 archive entries, 16 MiB per-entry / 32 MiB total decompressed caps, path-traversal and duplicate-entry rejection, strict same-origin/path/query redirect guard, zero retries on `403`/`429`/`404`/`500`/`502`/`504`, and at most one bounded retry on `503` (`Retry-After <= 5s`) or transient network errors.

## Testing

```bash
gofmt -l .
go vet ./...
go test -race -cover -count=1 ./...

# Opt-in live integration verification against sanidad.gob.es:
SANIDAD_CENTROS_LIVE=1 go test -v -count=1 -run TestLive ./...
```

## License

MIT License. Copyright (c) 2026 AbrahamCete.
