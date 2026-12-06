package middleware

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"slimebot/internal/auth"
	"slimebot/internal/constants"
	"slimebot/internal/sandbox"
	"slimebot/internal/server/apierrors"
)

// DaemonCLIWorkspace reads the terminal cwd after local token authentication.
func DaemonCLIWorkspace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if constants.ClientSurfaceFromContext(r.Context()) == constants.ClientSurfaceCLI {
			dir, err := url.PathUnescape(r.Header.Get("X-CLI-Working-Directory"))
			if err == nil && filepath.IsAbs(dir) {
				r = r.WithContext(sandbox.WithWorkingDirectory(r.Context(), filepath.Clean(dir)))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// RequireLocalToken authenticates the desktop renderer or CLI bridge on loopback.
func RequireLocalToken(cliToken, desktopToken string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if HasDesktopToken(r, desktopToken) {
				ctx := context.WithValue(r.Context(), constants.ContextAuthUsername, "desktop")
				next.ServeHTTP(w, r.WithContext(constants.WithClientSurface(ctx, constants.ClientSurfaceWeb)))
				return
			}
			if auth.IsLocalhost(r) {
				if cliToken != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CLI-Token")), []byte(cliToken)) == 1 {
					ctx := context.WithValue(r.Context(), constants.ContextAuthUsername, "admin")
					next.ServeHTTP(w, r.WithContext(constants.WithClientSurface(ctx, constants.ClientSurfaceCLI)))
					return
				}
			}
			apierrors.WriteJSONError(w, http.StatusUnauthorized, apierrors.APIError{Message: "Unauthorized."})
		})
	}
}

func HasDesktopToken(r *http.Request, desktopToken string) bool {
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return desktopToken != "" && bearer && auth.IsLocalhost(r) &&
		subtle.ConstantTimeCompare([]byte(token), []byte(desktopToken)) == 1
}
