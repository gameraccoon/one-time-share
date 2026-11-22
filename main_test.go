package main

import (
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
