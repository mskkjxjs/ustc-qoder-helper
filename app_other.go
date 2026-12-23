//go:build !windows

package main

import (
	"cmp"
	"context"
	"net"
	"os"
)

func runApp(ctx context.Context) error {
	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return err
	}
	return serve(ctx, listener, cmp.Or(os.Getenv("DATA_DIR"), "data"))
}
