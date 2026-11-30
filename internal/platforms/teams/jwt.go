package teams

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"slimebot/internal/platforms"
)

type signingKey struct {
	key          *rsa.PublicKey
	endorsements []string
}

type signingKeys struct {
	endpoint string
	mu       sync.Mutex
	keys     map[string]signingKey
	fetched  time.Time
}

func (k *signingKeys) get(ctx context.Context, client *http.Client, kid string) signingKey {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	key := k.keys[kid]
	if (key.key != nil && now.Sub(k.fetched) < time.Hour) || now.Sub(k.fetched) < time.Minute {
		return key
	}
	var response struct {
		Keys []struct {
			Kty, Kid, N, E string
			Endorsements   []string
		}
	}
	k.fetched = now
	if platforms.PlatformJSON(ctx, client, http.MethodGet, k.endpoint, nil, nil, &response) != nil {
		return signingKey{}
	}
	keys := make(map[string]signingKey, len(response.Keys))
	for _, candidate := range response.Keys {
		if candidate.Kty != "RSA" || candidate.Kid == "" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(candidate.N)
		e, errE := base64.RawURLEncoding.DecodeString(candidate.E)
		exponent := new(big.Int).SetBytes(e)
		if errN != nil || errE != nil || len(n) < 256 || len(n) > 1024 || !exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64() > 1<<31-1 {
			continue
		}
		keys[candidate.Kid] = signingKey{&rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent.Int64())}, candidate.Endorsements}
	}
	k.keys = keys
	return k.keys[kid]
}

func (a *adapter) verify(ctx context.Context, authorization string, e activity) bool {
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || len(token) > 16384 {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	var header struct{ Alg, Kid string }
	var claims struct {
		Iss, Aud   string
		Exp, Nbf   int64
		ServiceURL string
	}
	if !decodeJWTPart(parts[0], &header) || !decodeJWTPart(parts[1], &claims) || header.Alg != "RS256" || header.Kid == "" {
		return false
	}
	now := time.Now().Unix()
	if claims.Iss != "https://api.botframework.com" || claims.Aud != a.cfg.AppID || claims.Exp < now-300 || claims.Nbf > now+300 ||
		strings.TrimRight(claims.ServiceURL, "/") != strings.TrimRight(e.ServiceURL, "/") {
		return false
	}
	key := a.keys.get(ctx, a.client, header.Kid)
	if key.key == nil || (len(key.endorsements) > 0 && !slices.Contains(key.endorsements, e.ChannelID)) {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return err == nil && rsa.VerifyPKCS1v15(key.key, crypto.SHA256, digest[:], signature) == nil
}

func decodeJWTPart(data string, target any) bool {
	value, err := base64.RawURLEncoding.DecodeString(data)
	return err == nil && json.Unmarshal(value, target) == nil
}
