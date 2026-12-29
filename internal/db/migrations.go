package db

import (
	"embed"
	"io/fs"
)

//go:embed migrations
var files embed.FS

func Migrations() (fs.FS, error) {
	return fs.Sub(files, "migrations")
}
