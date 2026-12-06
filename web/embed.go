// Package web embeds the static Komabox Web Admin Dashboard, Catalog Browser/Reader, and API Explorer assets.
package web

import (
	"embed"
	"net/http"
)

//go:embed index.html app.css app.js
var assets embed.FS

// Handler returns an http.Handler serving the embedded Web Admin Dashboard.
func Handler() http.Handler {
	return http.FileServer(http.FS(assets))
}
