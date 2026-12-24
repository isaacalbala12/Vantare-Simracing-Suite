package supervisor

import "vantare/core/internal/updates"

// Las reglas de rutas y archivos son las del actualizador.
var (
	exclusiveFile  = updates.ExclusiveFile
	readLimited    = updates.ReadLimited
	removeOptional = updates.RemoveOptional
	fileAttributes = updates.FileAttributes
	lowerHex       = updates.LowerHex
)
