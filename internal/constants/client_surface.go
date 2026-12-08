package constants

import "context"

const (
	ClientSurfaceWeb       = "web"
	ClientSurfaceCLI       = "cli"
	ClientSurfaceMessaging = "messaging"
	ClientSurfaceScheduled = "scheduled"
)

type clientSurfaceContextKey struct{}
type messagingPlatformContextKey struct{}

func WithClientSurface(ctx context.Context, surface string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if surface == "" {
		return ctx
	}
	return context.WithValue(ctx, clientSurfaceContextKey{}, surface)
}

func ClientSurfaceFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	surface, _ := ctx.Value(clientSurfaceContextKey{}).(string)
	return surface
}

func WithMessagingPlatform(ctx context.Context, platform string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, messagingPlatformContextKey{}, platform)
}

func MessagingPlatformFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	platform, _ := ctx.Value(messagingPlatformContextKey{}).(string)
	return platform
}
