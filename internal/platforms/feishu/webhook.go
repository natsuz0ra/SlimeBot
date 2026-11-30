package feishu

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"slimebot/internal/platforms"
)

func (a *adapter) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	if a.cfg.ConnectionMode != "webhook" {
		http.NotFound(w, r)
		return
	}
	if !platforms.WebhookMethod(w, r, http.MethodPost) {
		return
	}
	body, ok := platforms.ReadWebhook(w, r)
	if !ok {
		return
	}
	var wrapper struct{ Encrypt string }
	if json.Unmarshal(body, &wrapper) != nil {
		http.Error(w, "Invalid Feishu event", http.StatusBadRequest)
		return
	}
	signature := r.Header.Get("X-Lark-Signature")
	signed := signature != "" && a.validSignature(r, body, signature)
	if signature != "" && !signed {
		http.Error(w, "Invalid Feishu signature", http.StatusUnauthorized)
		return
	}
	if wrapper.Encrypt != "" {
		body = decrypt(wrapper.Encrypt, a.cfg.EncryptKey)
		if body == nil {
			http.Error(w, "Invalid Feishu credentials", http.StatusUnauthorized)
			return
		}
	}
	var e eventPayload
	if json.Unmarshal(body, &e) != nil {
		http.Error(w, "Invalid Feishu event", http.StatusBadRequest)
		return
	}
	if e.Header.AppID != "" && e.Header.AppID != a.cfg.AppID {
		http.Error(w, "Invalid Feishu app", http.StatusUnauthorized)
		return
	}
	if a.cfg.VerificationToken != "" {
		token := e.Header.Token
		if token == "" {
			token = e.Token
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(a.cfg.VerificationToken)) != 1 {
			http.Error(w, "Invalid Feishu verification token", http.StatusUnauthorized)
			return
		}
	} else if !signed && !(e.Type == "url_verification" && wrapper.Encrypt != "") {
		http.Error(w, "Invalid Feishu signature", http.StatusUnauthorized)
		return
	}
	if e.Type == "url_verification" {
		platforms.JSONResponse(w, map[string]string{"challenge": e.Challenge})
		return
	}
	a.handle(e, "", body)
	platforms.JSONResponse(w, map[string]any{})
}

func (a *adapter) validSignature(r *http.Request, body []byte, signature string) bool {
	ts, nonce := r.Header.Get("X-Lark-Request-Timestamp"), r.Header.Get("X-Lark-Request-Nonce")
	seconds, err := strconv.ParseInt(ts, 10, 64)
	now := time.Now().Unix()
	if a.cfg.EncryptKey == "" || err != nil || seconds < now-300 || seconds > now+300 || nonce == "" {
		return false
	}
	hash := sha256.New()
	_, _ = hash.Write([]byte(ts + nonce + a.cfg.EncryptKey))
	_, _ = hash.Write(body)
	return subtle.ConstantTimeCompare([]byte(signature), []byte(hex.EncodeToString(hash.Sum(nil)))) == 1
}

func decrypt(encrypted, key string) []byte {
	data, err := base64.StdEncoding.DecodeString(encrypted)
	if key == "" || err != nil || len(data) <= aes.BlockSize || len(data)%aes.BlockSize != 0 {
		return nil
	}
	sum := sha256.Sum256([]byte(key))
	block, _ := aes.NewCipher(sum[:])
	iv, data := data[:aes.BlockSize], data[aes.BlockSize:]
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
	pad := int(data[len(data)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(data) {
		return nil
	}
	for _, value := range data[len(data)-pad:] {
		if int(value) != pad {
			return nil
		}
	}
	return data[:len(data)-pad]
}
