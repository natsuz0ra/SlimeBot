package cliapp

import (
	"context"

	sbruntime "slimebot/internal/runtime"
)

func attachLocalHost(ctx context.Context, dbPath string) (sbruntime.LocalHostState, bool) {
	return sbruntime.AttachLocalHost(ctx, dbPath)
}

func connectLocalHost(ctx context.Context, dbPath string) (sbruntime.LocalHostState, func(), error) {
	return sbruntime.ConnectLocalHost(ctx, dbPath)
}
