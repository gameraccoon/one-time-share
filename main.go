package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/gameraccoon/one-time-share/database"
	"github.com/google/uuid"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"
)

var globalStaticData StaticData

type StaticData struct {
	// limits of the default user (more users can be added to the db manually)
	defaultUserLimits UserLimits
	// database connection, always open while the server is running
	database *database.OneTimeShareDb
	// static configuration read from the config file
	config Config
}

type UserLimits struct {
	// how long the message is going to be available (zero means no limit)
	RetentionLimitMinutes int
	// max size of the message in bytes (zero means no limit)
	MaxMessageSizeBytes int
	// how often a new message can be created (zero means no limit)
	MessageCreationLimitMinutes int
}

type Config struct {
	// port that the server will listen to
	Port string
	// path to the database file
	DatabasePath string

	// if true, http will be used instead of https
	ForceUnprotectedHttp bool
	// path to the certificate file (ignored if ForceUnprotectedHttp is true)
	CertPath string
	// path to the key file (ignored if ForceUnprotectedHttp is true)
	KeyPath string

	// default retention limit in minutes
	DefaultRetentionLimitMinutes int
	// default max message size in bytes
	DefaultMaxMessageSizeBytes int
	// default message creation limit in minutes
	DefaultMessageCreationLimitMinutes int

	// origins of the static pages that are allowed to call the API from a browser
	AllowedOrigins []string
}

func readConfig(filePath string) error {
	file, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("error while reading config file: %w", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(file))
	decoder.DisallowUnknownFields()

	err = decoder.Decode(&globalStaticData.config)
	if err != nil {
		return fmt.Errorf("error while parsing config file: %w", err)
	}

	return nil
}

func setDefaultUserLimits() error {
	globalStaticData.database.SetUserLimits("default", globalStaticData.config.DefaultRetentionLimitMinutes, globalStaticData.config.DefaultMaxMessageSizeBytes, globalStaticData.config.DefaultMessageCreationLimitMinutes)

	globalStaticData.defaultUserLimits = UserLimits{
		RetentionLimitMinutes:       globalStaticData.config.DefaultRetentionLimitMinutes,
		MaxMessageSizeBytes:         globalStaticData.config.DefaultMaxMessageSizeBytes,
		MessageCreationLimitMinutes: globalStaticData.config.DefaultMessageCreationLimitMinutes,
	}

	return nil
}

func createNewMessage(w http.ResponseWriter, r *http.Request) {
	// check if the request is a POST request
	if r.Method != "POST" {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	err := r.ParseForm()
	if err != nil {
		http.Error(w, "Can't parse form", http.StatusBadRequest)
		return
	}

	userToken := r.Form.Get("user_token")
	if userToken == "" {
		http.Error(w, "user_token is empty", http.StatusBadRequest)
		return
	}

	isFound, retentionLimitMinutes, maxSizeBytes, messageCreationLimitMinutes := globalStaticData.database.GetUserLimits(userToken)

	if !isFound {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	if messageCreationLimitMinutes > 0 {
		// check if the user can create a new message
		lastCreationTime := globalStaticData.database.GetUserLastMessageCreationTime(userToken)
		// if there was a message created before
		if lastCreationTime > 0 {
			timePassedFromLastCreation := time.Now().Sub(time.Unix(lastCreationTime, 0))
			if timePassedFromLastCreation.Minutes() < float64(messageCreationLimitMinutes) {
				minutesLeft := messageCreationLimitMinutes - int(timePassedFromLastCreation.Minutes())
				http.Error(w, "Message creation limit reached. Wait for "+fmt.Sprintf("%d", minutesLeft)+" minute(s) and repeat", http.StatusBadRequest)
				return
			}
		}
	}

	messageData := r.Form.Get("message_data")
	if messageData == "" {
		http.Error(w, "message_data is empty", http.StatusBadRequest)
		return
	}

	if maxSizeBytes > 0 && len(messageData) > calculateStoredMessageLimit(maxSizeBytes) {
		http.Error(w, "Message is too big", http.StatusBadRequest)
		return
	}

	requestedRetentionLimitMinutes, err := strconv.Atoi(r.Form.Get("retention"))
	if err != nil {
		http.Error(w, "Can't parse retention limit", http.StatusBadRequest)
		return
	}

	if requestedRetentionLimitMinutes < 0 {
		http.Error(w, "Invalid retention limit", http.StatusBadRequest)
		return
	}

	if requestedRetentionLimitMinutes == 0 && retentionLimitMinutes > 0 {
		http.Error(w, "Can't set unlimited retention limit, not allowed", http.StatusBadRequest)
		return
	}

	if requestedRetentionLimitMinutes > 0 && retentionLimitMinutes > 0 && requestedRetentionLimitMinutes > retentionLimitMinutes {
		http.Error(w, "Requested retention limit is bigger than allowed", http.StatusBadRequest)
		return
	}

	globalStaticData.database.SetUserLastMessageCreationTime(userToken, time.Now().Unix())

	messageToken := uuid.New().String()
	var expireTimestamp int64 = 0
	if requestedRetentionLimitMinutes > 0 {
		expireTimestamp = time.Now().Add(time.Duration(requestedRetentionLimitMinutes) * time.Minute).Unix()
	}

	err = globalStaticData.database.SaveMessage(messageToken, expireTimestamp, messageData)
	if err != nil {
		log.Println("Error while saving message: ", err)
		http.Error(w, "Can't save message. Try again", http.StatusInternalServerError)
		return
	}

	// the static page builds the shared URL from its own location and this token
	_, err = fmt.Fprint(w, messageToken)
	if err != nil {
		log.Println("Error while writing response: ", err)
		return
	}
}

func tryConsumeExistingMessage(w http.ResponseWriter, r *http.Request) {
	// check if the request is a POST request
	if r.Method != "POST" {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	err := r.ParseForm()
	if err != nil {
		http.Error(w, "Can't parse form", http.StatusBadRequest)
		return
	}

	messageToken := r.Form.Get("message_token")
	if messageToken == "" {
		http.Error(w, "message_token is empty", http.StatusBadRequest)
		return
	}

	message, expireTimestamp := globalStaticData.database.TryConsumeMessage(messageToken)

	// we don't distinguish between not found and expired messages since this wouldn't be reliable
	// expireTimestamp == 0 means the message never expires
	if message != nil && (expireTimestamp == 0 || time.Now().Unix() < expireTimestamp) {
		// sanitize the message to escape newlines, quotes and other special characters
		sanitizedMessage := ""
		for _, char := range *message {
			if char == '\n' {
				sanitizedMessage += "\\n"
			} else if char == '"' {
				sanitizedMessage += "\\\""
			} else if char == '\\' {
				sanitizedMessage += "\\\\"
			} else {
				sanitizedMessage += string(char)
			}
		}

		_, err = fmt.Fprintf(w, `{"status": "ok", "message": "%s"}`, sanitizedMessage)
		if err != nil {
			log.Println("Error while writing response: ", err)
			return
		}
	} else {
		_, err = fmt.Fprint(w, `{"status": "not-found"}`)
		if err != nil {
			log.Println("Error while writing response: ", err)
			return
		}
	}
}

func getLimits(w http.ResponseWriter, r *http.Request) {
	// check if the request is a GET request
	if r.Method != "GET" {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	err := r.ParseForm()
	if err != nil {
		http.Error(w, "Can't parse form", http.StatusBadRequest)
		return
	}

	userToken := r.Form.Get("user_token")
	if userToken == "" {
		http.Error(w, "user_token is empty", http.StatusBadRequest)
		return
	}

	isFound, retentionLimitMinutes, messageLimitBytes, _ := globalStaticData.database.GetUserLimits(userToken)

	if !isFound {
		http.Error(w, "User not found", http.StatusNotFound)
		return
	}

	_, err = fmt.Fprintf(w, `{"message_limit_bytes": %d, "retention_limit_minutes": %d}`, messageLimitBytes, retentionLimitMinutes)
	if err != nil {
		log.Println("Error while writing response: ", err)
		return
	}
}

func isAllowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}

	for _, allowedOrigin := range globalStaticData.config.AllowedOrigins {
		if origin == allowedOrigin {
			return true
		}
	}

	return false
}

// withCors adds browser access headers to every API response, including errors,
// and answers preflight requests before they reach the API handlers.
func withCors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if isAllowedOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Requested-With")
			w.Header().Set("Access-Control-Max-Age", "600")
		}

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func handleRequests() {
	mux := http.NewServeMux()
	mux.HandleFunc("/save", createNewMessage)
	mux.HandleFunc("/consume", tryConsumeExistingMessage)
	mux.HandleFunc("/limits", getLimits)
	handler := withCors(mux)

	addr := ":" + globalStaticData.config.Port
	if globalStaticData.config.ForceUnprotectedHttp {
		err := http.ListenAndServe(addr, handler)
		if err != nil {
			log.Fatal(err)
		}
	} else {
		cert := globalStaticData.config.CertPath
		key := globalStaticData.config.KeyPath
		err := http.ListenAndServeTLS(addr, cert, key, handler)
		if err != nil {
			log.Fatal(err)
		}
	}
}

func startOldMessagesCleaner(db *database.OneTimeShareDb) {
	clearFrequency := time.Minute

	db.ClearExpiredMessages(time.Now().Unix())

	go func() {
		for {
			time.Sleep(clearFrequency)

			// this won't prevent from a race when trying to get data from already closed connection,
			// but it is a way to gracefully stop the thread
			if !db.IsConnectionOpened() {
				break
			}

			db.ClearExpiredMessages(time.Now().Unix())
		}
	}()
}

func main() {
	err := readConfig("app-config.json")
	if err != nil {
		log.Fatal("Error while reading config: ", err)
		return
	}

	db, err := database.ConnectDb(globalStaticData.config.DatabasePath)
	defer db.Disconnect()

	if err != nil {
		log.Fatal("Can't connect to database: ", err)
		return
	}

	database.UpdateVersion(db)
	globalStaticData.database = db

	err = setDefaultUserLimits()
	if err != nil {
		log.Fatal("Error while reading user defaultUserLimits: ", err)
		return
	}

	startOldMessagesCleaner(db)
	handleRequests()
}

func calculateStoredMessageLimit(plainTextSize int) int {
	// we have 16 bytes of overhead for AES-GCM, 12 bytes for IV
	// the message can be encrypted twice, so double the overhead
	// the data is base64 encoded, so we need to multiply by 4/3 and round up
	return ((16+12)*2+plainTextSize)*4/3 + 4
}
