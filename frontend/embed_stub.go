//go:build !withembed

package frontend

import "io/fs"

// DistFS returns nil when built without frontend embedding.
// Build with -tags withembed to embed the frontend.
func DistFS() fs.FS {
	return nil
}
