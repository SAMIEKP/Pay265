package ussd

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html css js
var staticFiles embed.FS

func StaticHandler() http.Handler {
	content, err := fs.Sub(staticFiles, ".")
	if err != nil {
		panic("embedded USSD simulator assets unavailable")
	}
	return http.FileServer(http.FS(content))
}
