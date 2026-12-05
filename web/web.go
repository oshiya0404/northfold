// Package web is the View layer. go:embed bakes these files into the Go
// binary, so the whole app ships as one file with no separate frontend server.
package web

import "embed"

//go:embed index.html style.css app.js
var Files embed.FS
