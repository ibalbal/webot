package ilink

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
	ilinkSDK "github.com/openilink/openilink-sdk-go"
)

// PendingBinds tracks in-flight QR bind sessions.
var PendingBinds = struct {
	sync.Mutex
	M map[string]*bindEntry
}{M: make(map[string]*bindEntry)}

type bindEntry struct {
	pollMu sync.Mutex
	client *ilinkSDK.Client
	qrCode string
	UserID string
	result *provider.BindPollResult // cached terminal result for reconnecting clients
}

// StartBind initiates a QR code bind flow.
func StartBind(ctx context.Context, userID string) (sessionID, qrURL string, err error) {
	client := ilinkSDK.NewClient("")
	qr, err := client.FetchQRCode(ctx)
	if err != nil {
		return "", "", fmt.Errorf("fetch qr: %w", err)
	}

	sessionID = "bind-" + rand.Text()

	PendingBinds.Lock()
	PendingBinds.M[sessionID] = &bindEntry{
		client: client,
		qrCode: qr.QRCode,
		UserID: userID,
	}
	PendingBinds.Unlock()

	return sessionID, qr.QRCodeImgContent, nil
}

// PollBind checks the QR status. Returns a BindPollResult.
// On "confirmed", the result is cached so reconnecting clients can retrieve it.
func PollBind(ctx context.Context, sessionID string) (*provider.BindPollResult, error) {
	PendingBinds.Lock()
	entry, ok := PendingBinds.M[sessionID]
	PendingBinds.Unlock()
	if !ok {
		return nil, fmt.Errorf("session not found")
	}
	// A reconnect can overlap the previous long poll on this QR code.
	entry.pollMu.Lock()
	defer entry.pollMu.Unlock()
	if entry.result != nil {
		return entry.result, nil
	}

	status, err := entry.client.PollQRStatus(ctx, entry.qrCode)
	if err != nil {
		return nil, err
	}

	switch status.Status {
	case "wait":
		return &provider.BindPollResult{Status: "wait"}, nil
	case "scaned":
		return &provider.BindPollResult{Status: "scanned"}, nil
	case "expired":
		// Refresh QR
		newQR, err := entry.client.FetchQRCode(ctx)
		if err != nil {
			return nil, fmt.Errorf("refresh qr: %w", err)
		}
		entry.qrCode = newQR.QRCode
		return &provider.BindPollResult{Status: "expired", QRURL: newQR.QRCodeImgContent}, nil
	case "confirmed":
		if status.ILinkBotID == "" {
			return nil, fmt.Errorf("no bot ID in confirmed status")
		}
		entry.client.SetToken(status.BotToken)
		if status.BaseURL != "" {
			entry.client.SetBaseURL(status.BaseURL)
		}

		creds := Credentials{
			BotID:       status.ILinkBotID,
			BotToken:    status.BotToken,
			BaseURL:     status.BaseURL,
			ILinkUserID: status.ILinkUserID,
		}
		credsJSON, _ := json.Marshal(creds)

		result := &provider.BindPollResult{Status: "confirmed", Credentials: credsJSON}

		// Reconnecting clients can reuse the terminal result briefly.
		// Schedule cleanup after 60s to avoid leaking memory.
		entry.result = result
		go func() {
			time.Sleep(60 * time.Second)
			PendingBinds.Lock()
			delete(PendingBinds.M, sessionID)
			PendingBinds.Unlock()
		}()

		return result, nil
	default:
		return &provider.BindPollResult{Status: status.Status}, nil
	}
}
