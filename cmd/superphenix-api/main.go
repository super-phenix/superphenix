package main

import (
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/server"
)

func main() {
	api.Run(server.DefaultProviders(), nil)
}
