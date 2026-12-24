package services

import (
	"net/url"
	"strings"
)

// ParseURL normaliza como el crate url: esquema y host en minúsculas, sin puerto
// por defecto y con "/" si no hay ruta. El issuer así escrito queda en disco.
func ParseURL(value string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Scheme == "" || u.Opaque != "" {
		return nil, ErrProtocol
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme == "http" || u.Scheme == "https" {
		if u.Hostname() == "" {
			return nil, ErrProtocol
		}
		u.Host = strings.ToLower(u.Host)
		if port := u.Port(); u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" || strings.HasSuffix(u.Host, ":") {
			u.Host = u.Host[:strings.LastIndexByte(u.Host, ':')]
		}
		if u.Path == "" {
			u.Path, u.RawPath = "/", ""
		}
	}
	return u, nil
}

// Join resuelve una referencia relativa a base.
func Join(base *url.URL, ref string) (*url.URL, error) {
	r, err := url.Parse(ref)
	if err != nil {
		return nil, ErrUnconfigured
	}
	return base.ResolveReference(r), nil
}

// SameOrigin compara esquema, host y puerto.
func SameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Host == b.Host
}

// Plain exige una URL sin consulta, fragmento ni credenciales.
func Plain(u *url.URL) bool {
	return u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.User == nil
}
