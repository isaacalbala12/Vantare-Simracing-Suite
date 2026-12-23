#!/bin/sh
# Compilación de publicación de los ejecutables Go: ./compilar.sh CARPETA-DE-SALIDA
#
# Los valores públicos entran por las mismas variables que la compilación Rust
# (VANTARE_VERSION, VANTARE_BUILD_CHANNEL, VANTARE_LICENSE_PUBLIC_KEYS…); las
# vacías dejan el valor de desarrollo. Nunca se usa la etiqueta qa_license.
# vantare-hub-host.exe lo renombra a vantare-hub.exe el empaquetado.
set -eu

[ $# -eq 1 ] || { echo "uso: $0 CARPETA-DE-SALIDA" >&2; exit 2; }
mkdir -p "$1"
out=$(cd "$1" && pwd)
cd "$(dirname "$0")"

flags="-s -w -H=windowsgui"
set_value() { # variable-de-Go valor
	[ -n "$2" ] || return 0
	case $2 in *[\'\"]*) echo "compilar.sh: comillas en el valor de $1" >&2; exit 2 ;; esac
	flags="$flags -X '$1=$2'"
}

services=vantare/core/internal/services
set_value $services.Version "${VANTARE_VERSION:-}"
set_value $services.Channel "${VANTARE_BUILD_CHANNEL:-}"
set_value $services.SupabaseURL "${VANTARE_SUPABASE_URL:-}"
set_value $services.SupabaseAnonKey "${VANTARE_SUPABASE_ANON_KEY:-}"
set_value $services.LicensePublicKeys "${VANTARE_LICENSE_PUBLIC_KEYS:-}"
set_value $services.ClerkIssuer "${VANTARE_CLERK_ISSUER:-}"
set_value $services.ClerkClientID "${VANTARE_CLERK_CLIENT_ID:-}"
set_value $services.ClerkRedirect "${VANTARE_CLERK_REDIRECT:-}"
set_value $services.AccountPortalURL "${VANTARE_CLERK_ACCOUNT_PORTAL_URL:-}"
set_value $services.AccountBridgeURL "${VANTARE_ACCOUNT_BRIDGE_URL:-}"
set_value $services.BillingEnvironment "${VANTARE_BILLING_ENVIRONMENT:-}"
set_value $services.PostHogKey "${VANTARE_POSTHOG_KEY:-}"
set_value vantare/core/internal/rights.buildChannel "${VANTARE_BUILD_CHANNEL:-}"
set_value vantare/core/internal/rights.buildPublicKeys "${VANTARE_LICENSE_PUBLIC_KEYS:-}"
set_value main.version "${VANTARE_VERSION:-}" # vantare-engineer
set_value main.channel "${VANTARE_BUILD_CHANNEL:-}"

# GOFIPS140: el módulo v1.0.0 ahorra 32 MB privados por proceso (ver go.mod).
export CGO_ENABLED=0 GOOS=windows GOARCH=amd64 GOFIPS140=v1.0.0
for name in vantare vantare-core vantare-services vantare-engineer vantare-hub-host; do
	go build -trimpath -tags= -ldflags "$flags" -o "$out/$name.exe" "./cmd/$name"
done
