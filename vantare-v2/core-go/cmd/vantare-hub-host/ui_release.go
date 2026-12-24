//go:build windows && !hubdev

package main

import "io/fs"

// Fuera de una instalación no hay interfaz que arrancar.
func developmentUI() (string, []string, error) { return "", nil, fs.ErrPermission }
