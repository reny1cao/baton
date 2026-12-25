// Package assets holds the files that are part of the program.
package assets

import _ "embed"

//go:embed baton.icns
var ICNS []byte

//go:embed baton.png
var PNG []byte

// MenuBar is the mark in one colour. macOS paints it to go with the menu bar.
//
//go:embed menubar.png
var MenuBar []byte
