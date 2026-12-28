package admin

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html transactions.html merchants.html ledger.html css js
var files embed.FS

func Handler() http.Handler {
	content, err := fs.Sub(files, ".")
	if err != nil {
		panic("embedded admin dashboard assets unavailable")
	}
	return http.FileServer(http.FS(content))
}
