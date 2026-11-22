package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gameraccoon/one-time-share/database"
	"github.com/stretchr/testify/require"
)

func consumeMessage(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()

	form := url.Values{"message_token": {token}}
	request := httptest.NewRequest("POST", "/consume", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()

	tryConsumeExistingMessage(recorder, request)
	return recorder
}

func TestConsumeMessageWithUnlimitedRetention(t *testing.T) {
	assert := require.New(t)
	const dbPath = "./consume_test.db"
	defer os.Remove(dbPath)

	db, err := database.ConnectDb(dbPath)
	assert.NoError(err)
	defer db.Disconnect()

	globalStaticData.database = db

	assert.NoError(db.SaveMessage("unlimited", 0, "encrypted-unlimited"))
	assert.NoError(db.SaveMessage("expired", 100, "encrypted-expired"))

	unlimitedResponse := consumeMessage(t, "unlimited")
	assert.Equal(200, unlimitedResponse.Code)
	assert.JSONEq(`{"status": "ok", "message": "encrypted-unlimited"}`, unlimitedResponse.Body.String())

	expiredResponse := consumeMessage(t, "expired")
	assert.Equal(200, expiredResponse.Code)
	assert.JSONEq(`{"status": "not-found"}`, expiredResponse.Body.String())
}

func TestCorsHeaders(t *testing.T) {
	assert := require.New(t)
	previousConfig := globalStaticData.config
	defer func() { globalStaticData.config = previousConfig }()
	globalStaticData.config.AllowedOrigins = []string{"https://1ts.dev"}

	handler := withCors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "test error", http.StatusBadRequest)
	}))

	allowedRequest := httptest.NewRequest("POST", "/save", nil)
	allowedRequest.Header.Set("Origin", "https://1ts.dev")
	allowedResponse := httptest.NewRecorder()
	handler.ServeHTTP(allowedResponse, allowedRequest)
	assert.Equal("https://1ts.dev", allowedResponse.Header().Get("Access-Control-Allow-Origin"))
	assert.Equal("Origin", allowedResponse.Header().Get("Vary"))
	assert.Equal(http.StatusBadRequest, allowedResponse.Code)

	preflightRequest := httptest.NewRequest("OPTIONS", "/save", nil)
	preflightRequest.Header.Set("Origin", "https://1ts.dev")
	preflightResponse := httptest.NewRecorder()
	handler.ServeHTTP(preflightResponse, preflightRequest)
	assert.Equal(http.StatusNoContent, preflightResponse.Code)
	assert.Equal("GET, POST, OPTIONS", preflightResponse.Header().Get("Access-Control-Allow-Methods"))
	assert.Equal("https://1ts.dev", preflightResponse.Header().Get("Access-Control-Allow-Origin"))

	otherRequest := httptest.NewRequest("GET", "/limits", nil)
	otherRequest.Header.Set("Origin", "https://other.example")
	otherResponse := httptest.NewRecorder()
	handler.ServeHTTP(otherResponse, otherRequest)
	assert.Empty(otherResponse.Header().Get("Access-Control-Allow-Origin"))
}
