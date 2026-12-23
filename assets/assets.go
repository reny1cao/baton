// Package assets holds the files that are part of the program.
package assets

import _ "embed"

//go:embed baton.icns
var ICNS []byte

//go:embed baton.png
var PNG []byte
