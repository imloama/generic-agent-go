//go:build withembed

package frontend

import (
	"embed"
	"io/fs"
)

//go:embed all:web/dist
var distFS embed.FS

// DistFS returns the embedded frontend filesystem.
func DistFS() fs.FS {
	sub, err := fs.Sub(distFS, "web/dist")
	if err != nil {
		return nil
	}
	return sub
}
