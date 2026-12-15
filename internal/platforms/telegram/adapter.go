package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"slimebot/internal/platforms"
)

type Adapter struct {
	token string
	http  *http.Client
}

func NewAdapter(token string) *Adapter {
	client := platforms.NewHTTPClient(45 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Adapter{
		token: strings.TrimSpace(token),
		http:  client,
	}
}

func (a *Adapter) getAPIURL(method string) string {
	return "https://api.telegram.org/bot" + url.PathEscape(a.token) + "/" + method
}

func (a *Adapter) getFileURL(filePath string) string {
	return "https://api.telegram.org/file/bot" + url.PathEscape(a.token) + "/" + strings.TrimLeft(strings.TrimSpace(filePath), "/")
}

// doRequest keeps credential-bearing Telegram URLs and response details out of errors.
func (a *Adapter) doRequest(ctx context.Context, httpMethod, apiURL, operation string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, httpMethod, apiURL, body)
	if err != nil {
		return nil, platforms.PublicConnectionError("Telegram " + operation + " request is invalid.")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if operation == "sendMessage" {
			return nil, platforms.ErrPlatformUnreachable
		}
		return nil, platforms.PublicConnectionError("Telegram " + operation + " request failed.")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if operation == "sendMessage" {
			return nil, platforms.PlatformHTTPError(resp.StatusCode)
		}
		return nil, platforms.PublicConnectionError(fmt.Sprintf("Telegram %s returned HTTP %d.", operation, resp.StatusCode))
	}
	return resp, nil
}

func (a *Adapter) postJSON(ctx context.Context, method string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := a.doRequest(ctx, http.MethodPost, a.getAPIURL(method), method, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var result struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || !result.OK {
		return platforms.PublicConnectionError("Telegram " + method + " returned an unsuccessful response.")
	}
	return nil
}

func (a *Adapter) getMe(ctx context.Context) (user, error) {
	resp, err := a.doRequest(ctx, http.MethodGet, a.getAPIURL("getMe"), "getMe", nil)
	if err != nil {
		return user{}, err
	}
	defer resp.Body.Close()
	var result getMeResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil || !result.OK || result.Result.ID == 0 {
		return user{}, platforms.PublicConnectionError("Telegram getMe did not return a bot identity.")
	}
	return result.Result, nil
}

// GetUpdates calls Telegram getUpdates long-polling for incremental updates.
func (a *Adapter) GetUpdates(ctx context.Context, offset int64, timeoutSeconds int) ([]update, error) {
	if a == nil || strings.TrimSpace(a.token) == "" {
		return nil, fmt.Errorf("telegram token is empty")
	}

	query := url.Values{}
	query.Set("timeout", strconv.Itoa(timeoutSeconds))
	if offset > 0 {
		query.Set("offset", strconv.FormatInt(offset, 10))
	}
	apiURL := a.getAPIURL("getUpdates") + "?" + query.Encode()

	resp, err := a.doRequest(ctx, http.MethodGet, apiURL, "getUpdates", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var payload getUpdatesResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || !payload.OK {
		return nil, platforms.PublicConnectionError("Telegram getUpdates returned an unsuccessful response.")
	}
	return payload.Result, nil
}

func (a *Adapter) ResolveFilePath(ctx context.Context, fileID string) (string, error) {
	if a == nil || strings.TrimSpace(a.token) == "" {
		return "", fmt.Errorf("telegram token is empty")
	}
	trimmedFileID := strings.TrimSpace(fileID)
	if trimmedFileID == "" {
		return "", fmt.Errorf("telegram file id is empty")
	}
	query := url.Values{}
	query.Set("file_id", trimmedFileID)
	apiURL := a.getAPIURL("getFile") + "?" + query.Encode()

	resp, err := a.doRequest(ctx, http.MethodGet, apiURL, "getFile", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var payload getFileResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || !payload.OK || payload.Result == nil || strings.TrimSpace(payload.Result.FilePath) == "" {
		return "", fmt.Errorf("telegram getFile returned empty file path")
	}
	return payload.Result.FilePath, nil
}

func (a *Adapter) DownloadFile(ctx context.Context, fileID string, maxBytes int64) ([]byte, string, error) {
	filePath, err := a.ResolveFilePath(ctx, fileID)
	if err != nil {
		return nil, "", err
	}
	data, err := a.DownloadFileByPath(ctx, filePath, maxBytes)
	if err != nil {
		return nil, "", err
	}
	return data, filepath.Base(strings.TrimSpace(filePath)), nil
}

func (a *Adapter) DownloadFileByPath(ctx context.Context, filePath string, maxBytes int64) ([]byte, error) {
	if a == nil || strings.TrimSpace(a.token) == "" {
		return nil, fmt.Errorf("telegram token is empty")
	}
	trimmedPath := strings.TrimSpace(filePath)
	if trimmedPath == "" {
		return nil, fmt.Errorf("telegram file path is empty")
	}
	if maxBytes <= 0 {
		return nil, fmt.Errorf("max bytes must be greater than 0")
	}
	resp, err := a.doRequest(ctx, http.MethodGet, a.getFileURL(trimmedPath), "file download", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, maxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("telegram file download read failed")
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("telegram file exceeds max size limit")
	}
	return body, nil
}

func collectMediaCandidates(msg *message) []mediaCandidate {
	if msg == nil {
		return nil
	}
	items := make([]mediaCandidate, 0, 4)
	if len(msg.Photo) > 0 {
		best := msg.Photo[0]
		for _, p := range msg.Photo[1:] {
			if p.FileSize > best.FileSize {
				best = p
			}
		}
		if strings.TrimSpace(best.FileID) != "" {
			items = append(items, mediaCandidate{
				Source:         "photo",
				ProviderFileID: strings.TrimSpace(best.FileID),
				Name:           "photo.jpg",
				MimeType:       "image/jpeg",
				SizeBytes:      best.FileSize,
			})
		}
	}
	if msg.Voice != nil && strings.TrimSpace(msg.Voice.FileID) != "" {
		items = append(items, mediaCandidate{
			Source:         "voice",
			ProviderFileID: strings.TrimSpace(msg.Voice.FileID),
			Name:           "voice.ogg",
			MimeType:       strings.TrimSpace(msg.Voice.MimeType),
			SizeBytes:      msg.Voice.FileSize,
		})
	}
	if msg.Audio != nil && strings.TrimSpace(msg.Audio.FileID) != "" {
		items = append(items, mediaCandidate{
			Source:         "audio",
			ProviderFileID: strings.TrimSpace(msg.Audio.FileID),
			Name:           strings.TrimSpace(msg.Audio.FileName),
			MimeType:       strings.TrimSpace(msg.Audio.MimeType),
			SizeBytes:      msg.Audio.FileSize,
		})
	}
	if msg.Document != nil && strings.TrimSpace(msg.Document.FileID) != "" {
		items = append(items, mediaCandidate{
			Source:         "document",
			ProviderFileID: strings.TrimSpace(msg.Document.FileID),
			Name:           strings.TrimSpace(msg.Document.FileName),
			MimeType:       strings.TrimSpace(msg.Document.MimeType),
			SizeBytes:      msg.Document.FileSize,
		})
	}
	return items
}

// SendText delivers Markdown using Telegram's HTML formatting.
func (a *Adapter) SendText(chatID string, text string) error {
	return a.SendTextWithContext(context.Background(), chatID, text, nil)
}

func (a *Adapter) SendTextWithContext(ctx context.Context, chatID, text string, meta map[string]string) error {
	return platforms.SendTextChunks(platforms.SplitMarkdownText("telegram", text), func(chunk string) error {
		formatted := platforms.MarkdownToTelegramHTML(chunk)
		if formatted == "" {
			return nil
		}
		payload := telegramMessagePayload(chatID, formatted, meta)
		payload["parse_mode"] = "HTML"
		err := a.postJSON(ctx, "sendMessage", payload)
		var status platforms.PlatformHTTPError
		if !errors.As(err, &status) || status != http.StatusBadRequest {
			return err
		}
		plain := platforms.StripMarkdown(chunk, true)
		if plain == "" {
			return err
		}
		return a.postJSON(ctx, "sendMessage", telegramMessagePayload(chatID, plain, meta))
	})
}

// SendApprovalKeyboard sends an approval prompt with an inline keyboard.
func (a *Adapter) SendApprovalKeyboard(chatID string, text string, approveData string, rejectData string) error {
	return a.SendApprovalWithContext(context.Background(), chatID, text, approveData, rejectData, nil)
}

func (a *Adapter) SendApprovalWithContext(ctx context.Context, chatID, text, approveData, rejectData string, meta map[string]string) error {
	payload := telegramMessagePayload(chatID, text, meta)
	payload["reply_markup"] = map[string]any{
		"inline_keyboard": [][]map[string]string{{
			{"text": platforms.ApprovalText(ctx, "同意", "Approve"), "callback_data": approveData},
			{"text": platforms.ApprovalText(ctx, "拒绝", "Reject"), "callback_data": rejectData},
		}},
	}
	return a.postJSON(ctx, "sendMessage", payload)
}

func telegramMessagePayload(chatID, text string, meta map[string]string) map[string]any {
	payload := map[string]any{"chat_id": strings.TrimSpace(chatID), "text": text}
	if threadID, err := strconv.ParseInt(meta["message_thread_id"], 10, 64); err == nil && threadID > 0 {
		payload["message_thread_id"] = threadID
	}
	return payload
}

// AnswerCallbackQuery acknowledges a button press so Telegram stops the loading spinner.
func (a *Adapter) AnswerCallbackQuery(callbackQueryID string, text string) error {
	return a.answerCallbackQuery(context.Background(), callbackQueryID, text)
}

func (a *Adapter) answerCallbackQuery(ctx context.Context, callbackQueryID string, text string) error {
	payload := map[string]any{
		"callback_query_id": strings.TrimSpace(callbackQueryID),
	}
	if strings.TrimSpace(text) != "" {
		payload["text"] = text
	}
	return a.postJSON(ctx, "answerCallbackQuery", payload)
}
