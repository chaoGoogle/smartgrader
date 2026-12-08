//go:build embed_frontend

package server

import (
	"embed"
	"io/fs"
)

//go:embed all:webdist
var rawWebDist embed.FS

func embeddedSPAFS() fs.FS {
	sub, err := fs.Sub(rawWebDist, "webdist")
	if err != nil {
		return nil
	}
	return sub
}
