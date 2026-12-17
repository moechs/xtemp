// Package web embeds the browser interface into the single binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static/*
var embedded embed.FS

// FS returns the embedded static asset filesystem.
func FS() fs.FS {
	sub, err := fs.Sub(embedded, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// ContentType returns a content type for embedded static files.
func ContentType(name string) string {
	switch {
	case len(name) > 5 && name[len(name)-5:] == ".html":
		return "text/html; charset=utf-8"
	case len(name) > 3 && name[len(name)-3:] == ".js":
		return "application/javascript; charset=utf-8"
	case len(name) > 4 && name[len(name)-4:] == ".css":
		return "text/css; charset=utf-8"
	case len(name) > 4 && name[len(name)-4:] == ".svg":
		return "image/svg+xml"
	default:
		return "application/octet-stream"
	}
}
