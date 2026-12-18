// Package web embeds the frontend assets (mma.html + player scripts) into the binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed assets dist
var assets embed.FS

// Asset returns the content of a file stored under assets/.
func Asset(name string) ([]byte, error) {
	return fs.ReadFile(assets, "assets/"+name)
}

// Dist returns a built frontend file under dist/ (e.g. viewer/index.html).
func Dist(name string) ([]byte, error) {
	return fs.ReadFile(assets, "dist/"+name)
}
