# core-go

Núcleo de Vantare y puente del Hub en Go (módulo `vantare/core`, solo Windows, sin cgo). La referencia de comportamiento es el Rust de `../native`.

## Carpetas

| Carpeta | Qué es |
|---|---|
| `cmd/vantare` | arranque y supervisor de los demás procesos |
| `cmd/vantare-core` | lee el simulador, calcula y publica las fotos |
| `cmd/vantare-services` | cuenta, licencias y demás servicios en red |
| `cmd/vantare-engineer` | radio y voz del Ingeniero |
| `cmd/vantare-hub-host` | puente entre la interfaz del Hub y el núcleo |
| `cmd/comparar` | compara la salida de Go con la de Rust |
| `cmd/lmu-simulado` | se hace pasar por LMU (solo desarrollo) |
| `internal/domain`, `internal/core` | modelo y cálculo de las fotos |
| `internal/lmu`, `internal/adapter`, `internal/crt` | adaptador de LMU |
| `internal/ipc`, `internal/jsonx` | contrato entre procesos, tuberías, archivos y JSON como `serde_json` |
| `internal/app`, `internal/supervisor`, `internal/updates` | ciclo de vida y actualizaciones |
| `internal/flows`, `internal/runtimeservice` | eventos, grabación y anfitrión de servicios |
| `internal/services`, `internal/license`, `internal/rights` | servicios, licencias y derechos |
| `internal/strategy`, `internal/engineer`, `internal/launcher` | Estrategia, Ingeniero y Lanzador |
| `internal/hubhost` | los módulos de cada pantalla del Hub |
| `internal/guard` | única forma de lanzar goroutines |

## Compilar

```sh
go build ./...                 # desarrollo
./compilar.sh CARPETA          # ejecutables de publicación (GOFIPS140=v1.0.0)
```

## Probar

```sh
gofmt -l .
go vet ./...
go test ./...
GOFIPS140=v1.0.0 go test ./internal/license ./internal/rights ./internal/services/account ./internal/services/updatemanifest
```

Las pruebas leen los datos de `../native` y `../testdata` por ruta relativa. Las tuberías, procesos y archivos que crean son propios y temporales.

## Comparar con Rust

```sh
go run ./cmd/comparar -corpus lmu   -rust ../native/runtime/tests/golden/lmu.jsonl.gz   -testdata ../testdata
go run ./cmd/comparar -corpus lmu47 -rust ../native/runtime/tests/golden/lmu47.jsonl.gz -testdata ../testdata
```

También compara dos archivos (`-rust a.jsonl -go b.jsonl`) o dos programas que leen la misma grabación (`-rust-programa`, `-go-programa`, `-grabacion`).

## LMU simulado

```sh
go run ./cmd/lmu-simulado -grabacion ../testdata/rust-port/lmu47-high-rate-60s.tar.gz -duracion 10m
# por un circuito de verdad; con otro -circuito, el Mapa tiene que aprenderlo
go run ./cmd/lmu-simulado -grabacion ../testdata/rust-port/lmu47-high-rate-60s.tar.gz -trazado ../native/compositor/src/widgets/track_map/pistas/circuit-de-la-sarthe.bin
```

Crea `LMU_Data` y la REST local con 47 coches; después se arranca `vantare-core --live` y lo lee como si fuera el juego. `-semilla` repite una carrera, `-cambios 30s` fuerza pausas, menús y reaperturas, `-final 5m` acaba cada sesión con su bandera a cuadros, y `-marcas` anota cuándo se escribe cada instante para medir retraso. No va en el instalador.
