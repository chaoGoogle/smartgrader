//go:build !embed_frontend

package server

import "io/fs"

func embeddedSPAFS() fs.FS {
	return nil
}
