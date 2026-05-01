package assets

import "embed"

//go:embed *.json *.txt *.py
var FS embed.FS
