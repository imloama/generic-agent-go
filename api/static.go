package api

import (
	"io/fs"

	"github.com/imloama/generic-agent/frontend"
)

// FrontendFS returns the embedded frontend filesystem.
// Returns nil when built without the withembed tag.
func FrontendFS() fs.FS {
	return frontend.DistFS()
}
