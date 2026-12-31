package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist/checkout
var checkoutRaw embed.FS

//go:embed all:dist/admin
var adminRaw embed.FS

func CheckoutFS() fs.FS {
	sub, err := fs.Sub(checkoutRaw, "dist/checkout")
	if err != nil {
		return checkoutRaw
	}
	return sub
}

func AdminFS() fs.FS {
	sub, err := fs.Sub(adminRaw, "dist/admin")
	if err != nil {
		return adminRaw
	}
	return sub
}
