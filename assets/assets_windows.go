package assets

import "embed"

// ICO is the icon in the Start menu.
//
//go:embed baton.ico
var ICO []byte

// Tray has the icon beside the clock, as large as Windows may want it. In each file
// it is there eleven times: with nothing new, with 1 to 9, and with more.
//
//go:embed tray-*.png
var Tray embed.FS
