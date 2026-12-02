package wecom

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

// WXBizMsgCrypt implements the WeCom callback message envelope.
type WXBizMsgCrypt struct {
	key              []byte
	token, receiveID string
}

const invalidCiphertext = platforms.PublicConnectionError("Invalid WeCom callback ciphertext.")

func NewWXBizMsgCrypt(token, encodingAESKey, receiveID string) (*WXBizMsgCrypt, error) {
	key, err := base64.RawStdEncoding.DecodeString(encodingAESKey)
	if err != nil || len(key) != 32 || token == "" || receiveID == "" {
		return nil, platforms.PublicConnectionError("Invalid WeCom callback encryption credentials.")
	}
	return &WXBizMsgCrypt{key: key, token: token, receiveID: receiveID}, nil
}

func (c *WXBizMsgCrypt) signature(timestamp, nonce, encrypted string) string {
	parts := []string{c.token, timestamp, nonce, encrypted}
	slices.Sort(parts)
	sum := sha1.Sum([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:])
}

func (c *WXBizMsgCrypt) Decrypt(signature, timestamp, nonce, encrypted string) ([]byte, error) {
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	now := time.Now().Unix()
	if err != nil || seconds < now-300 || seconds > now+300 || nonce == "" ||
		subtle.ConstantTimeCompare([]byte(signature), []byte(c.signature(timestamp, nonce, encrypted))) != 1 {
		return nil, platforms.PublicConnectionError("Invalid WeCom callback signature.")
	}
	data, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil || len(data) == 0 || len(data)%32 != 0 {
		return nil, invalidCiphertext
	}
	block, _ := aes.NewCipher(c.key)
	cipher.NewCBCDecrypter(block, c.key[:aes.BlockSize]).CryptBlocks(data, data)
	padding := int(data[len(data)-1])
	if padding < 1 || padding > 32 || padding > len(data)-20 {
		return nil, invalidCiphertext
	}
	for _, p := range data[len(data)-padding:] {
		if int(p) != padding {
			return nil, invalidCiphertext
		}
	}
	data = data[:len(data)-padding]
	size := uint64(binary.BigEndian.Uint32(data[16:20]))
	if size > uint64(len(data)-20) {
		return nil, invalidCiphertext
	}
	end := 20 + int(size)
	if subtle.ConstantTimeCompare(data[end:], []byte(c.receiveID)) != 1 {
		return nil, invalidCiphertext
	}
	return data[20:end], nil
}

func (c *WXBizMsgCrypt) Encrypt(message []byte, timestamp, nonce string) (string, string, error) {
	if len(message) > platforms.MaxPlatformPayload {
		return "", "", invalidCiphertext
	}
	data := make([]byte, 16, 20+len(message)+len(c.receiveID)+32)
	_, _ = rand.Read(data)
	data = binary.BigEndian.AppendUint32(data, uint32(len(message)))
	data = append(data, message...)
	data = append(data, c.receiveID...)
	padding := 32 - len(data)%32
	for range padding {
		data = append(data, byte(padding))
	}
	block, _ := aes.NewCipher(c.key)
	cipher.NewCBCEncrypter(block, c.key[:aes.BlockSize]).CryptBlocks(data, data)
	encrypted := base64.StdEncoding.EncodeToString(data)
	return encrypted, c.signature(timestamp, nonce, encrypted), nil
}
