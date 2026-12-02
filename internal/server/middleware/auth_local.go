package middleware

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"slimebot/internal/auth"
	"slimebot/internal/constants"
	"slimebot/internal/server/apierrors"
)

// RequireLocalToken authenticates the desktop renderer or CLI bridge on loopback.
func RequireLocalToken(cliToken, desktopToken string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth.IsLocalhost(r) {
				if desktopToken != "" {
					token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
					if bearer && subtle.ConstantTimeCompare([]byte(token), []byte(desktopToken)) == 1 {
						ctx := context.WithValue(r.Context(), constants.ContextAuthUsername, "desktop")
						next.ServeHTTP(w, r.WithContext(constants.WithClientSurface(ctx, constants.ClientSurfaceWeb)))
						return
					}
				} else if cliToken != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CLI-Token")), []byte(cliToken)) == 1 {
					ctx := context.WithValue(r.Context(), constants.ContextAuthUsername, "admin")
					next.ServeHTTP(w, r.WithContext(constants.WithClientSurface(ctx, constants.ClientSurfaceCLI)))
					return
				}
			}
			apierrors.WriteJSONError(w, http.StatusUnauthorized, apierrors.APIError{Message: "Unauthorized."})
		})
	}
}
