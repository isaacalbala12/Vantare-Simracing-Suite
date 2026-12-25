module vantare/core

go 1.27.5

require golang.org/x/sys v0.51.0

// El módulo criptográfico v1.0.0 (compilar.sh) no arrastra los 32 MiB de búfer
// de entropía que Windows cuenta como memoria privada; el modo FIPS va apagado.
godebug fips140=off
