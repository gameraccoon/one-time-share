package database

import (
	"database/sql"
	"errors"
	"fmt"
	_ "github.com/mattn/go-sqlite3"
	"log"
	"sync"
)

type dbConnection struct {
	conn *sql.DB
}

func (connection *dbConnection) Connect(fileName string) error {
	conn, err := sql.Open("sqlite3", fileName)
	if err != nil {
		return err
	}

	connection.conn = conn
	return nil
}

func (connection *dbConnection) IsConnectionOpened() bool {
	return connection.conn != nil
}

func (connection *dbConnection) Disconnect() {
	if connection.conn == nil {
		return
	}

	_ = connection.conn.Close()
	connection.conn = nil
}

func (connection *dbConnection) Exec(query string, args ...any) {
	if !connection.IsConnectionOpened() {
		log.Print("database is closed")
		return
	}

	_, err := connection.conn.Exec(query, args...)
	if err != nil {
		log.Fatal(err.Error())
	}
}

func (connection *dbConnection) Query(query string, args ...any) (*sql.Rows, error) {
	if !connection.IsConnectionOpened() {
		return nil, errors.New("database is closed")
	}

	return connection.conn.Query(query, args...)
}

type OneTimeShareDb struct {
	db    dbConnection
	mutex sync.Mutex
}

func init() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)
}

func ConnectDb(path string) (database *OneTimeShareDb, err error) {
	database = &OneTimeShareDb{}

	err = database.db.Connect(path)

	if err != nil {
		return
	}

	database.db.Exec("CREATE TABLE IF NOT EXISTS" +
		" global_vars(name TEXT PRIMARY KEY" +
		",integer_value INTEGER" +
		",string_value TEXT" +
		")")

	database.db.Exec("CREATE TABLE IF NOT EXISTS" +
		" users(id INTEGER NOT NULL PRIMARY KEY" +
		",token TEXT NOT NULL UNIQUE" +
		",retention_limit_minutes INTEGER NOT NULL" +
		",max_size_bytes INTEGER NOT NULL" +
		",message_creation_limit_minutes INTEGER NOT NULL" +
		",last_message_creation_timestamp INTEGER" +
		")")

	database.db.Exec("CREATE TABLE IF NOT EXISTS" +
		" messages(id INTEGER NOT NULL PRIMARY KEY" +
		",message_token TEXT NOT NULL UNIQUE" +
		",expire_timestamp INTEGER NOT NULL" +
		",format_version INTEGER NOT NULL DEFAULT 1" + // unused for now
		",data TEXT NOT NULL" +
		")")

	database.db.Exec("CREATE INDEX IF NOT EXISTS" +
		" token_index ON users(token)")

	database.db.Exec("CREATE INDEX IF NOT EXISTS" +
		" token_index ON messages(token)")

	return
}

func (database *OneTimeShareDb) IsConnectionOpened() bool {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	return database.db.IsConnectionOpened()
}

func (database *OneTimeShareDb) Disconnect() {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	database.db.Disconnect()
}

func (database *OneTimeShareDb) GetDatabaseVersion() (version string) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	rows, err := database.db.Query("SELECT string_value FROM global_vars WHERE name=?", "version")

	if err != nil {
		log.Fatal(err.Error())
	}
	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	if rows.Next() {
		err := rows.Scan(&version)
		if err != nil {
			log.Fatal(err.Error())
		}
	} else {
		// that means it's a new clean database
		version = latestVersion
	}

	return
}

func (database *OneTimeShareDb) SetDatabaseVersion(version string) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	database.db.Exec("DELETE FROM global_vars WHERE name=?", "version")
	database.db.Exec("INSERT INTO global_vars (name, string_value) VALUES (?, ?)", "version", version)
}

func (database *OneTimeShareDb) SetUserLimits(token string, retentionLimitMinutes int, maxSizeBytes int, messageCreationLimitMinutes int) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	rows, err := database.db.Query("SELECT id FROM users WHERE token=?", token)
	if err != nil {
		log.Fatal(err.Error())
	}

	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	hasUser := rows.Next()

	err = rows.Close()
	if err != nil {
		log.Fatal(err)
	}

	if hasUser {
		database.db.Exec("UPDATE users SET retention_limit_minutes=?, max_size_bytes=?, message_creation_limit_minutes=? WHERE token=?", retentionLimitMinutes, maxSizeBytes, messageCreationLimitMinutes, token)
	} else {
		database.db.Exec("INSERT INTO users (token, retention_limit_minutes, max_size_bytes, message_creation_limit_minutes) VALUES (?, ?, ?, ?)", token, retentionLimitMinutes, maxSizeBytes, messageCreationLimitMinutes)
	}
}

func (database *OneTimeShareDb) GetUserLimits(token string) (isFound bool, retentionLimitMinutes int, maxSizeBytes int, messageCreationLimitMinutes int) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	rows, err := database.db.Query("SELECT retention_limit_minutes, max_size_bytes, message_creation_limit_minutes FROM users WHERE token=?", token)
	if err != nil {
		log.Fatal(err.Error())
	}
	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	if rows.Next() {
		isFound = true
		err := rows.Scan(&retentionLimitMinutes, &maxSizeBytes, &messageCreationLimitMinutes)
		if err != nil {
			log.Fatal(err.Error())
		}
	} else {
		isFound = false
	}

	return
}

func (database *OneTimeShareDb) DoesUserExist(token string) bool {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	rows, err := database.db.Query("SELECT id FROM users WHERE token=?", token)
	if err != nil {
		log.Fatal(err.Error())
		return false
	}

	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	return rows.Next()
}

func (database *OneTimeShareDb) RemoveUserByToken(token string) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	database.db.Exec("DELETE FROM users WHERE token=?", token)
}

func (database *OneTimeShareDb) SetUserLastMessageCreationTime(token string, timestamp int64) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	database.db.Exec("UPDATE users SET last_message_creation_timestamp=? WHERE token=?", timestamp, token)
}

func (database *OneTimeShareDb) GetUserLastMessageCreationTime(token string) (timestamp int64) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	rows, err := database.db.Query("SELECT last_message_creation_timestamp FROM users WHERE token=? AND last_message_creation_timestamp IS NOT NULL", token)
	if err != nil {
		log.Fatal(err.Error())
		return
	}

	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	if rows.Next() {
		err := rows.Scan(&timestamp)
		if err != nil {
			log.Fatal(err.Error())
		}
	} else {
		return 0
	}

	return
}

func (database *OneTimeShareDb) SaveMessage(messageToken string, expireTimestamp int64, data string) error {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	// check if we have any messages with this message_token
	rows, err := database.db.Query("SELECT id FROM messages WHERE message_token=?", messageToken)
	if err != nil {
		log.Fatal(err.Error())
		return err
	}

	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	if rows.Next() {
		// we already have a message with this message_token
		return fmt.Errorf("message with message_token '%s' already exists", messageToken)
	}

	err = rows.Close()
	if err != nil {
		log.Fatal(err)
	}

	database.db.Exec("INSERT INTO messages (message_token, expire_timestamp, data) VALUES (?, ?, ?)", messageToken, expireTimestamp, data)
	return nil
}

func (database *OneTimeShareDb) TryConsumeMessage(messageToken string) (data *string, expireTimestamp int64) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	rows, err := database.db.Query("SELECT id, data, expire_timestamp FROM messages WHERE message_token=?", messageToken)
	if err != nil {
		log.Fatal(err.Error())
	}

	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			log.Fatal(err.Error())
		}
	}(rows)

	id := -1
	if rows.Next() {
		err := rows.Scan(&id, &data, &expireTimestamp)
		if err != nil {
			log.Fatal(err.Error())
		}
	} else {
		return nil, 0
	}

	err = rows.Close()
	if err != nil {
		log.Fatal(err)
	}

	if id != -1 {
		database.db.Exec("DELETE FROM messages WHERE id=?", id)
	} else {
		log.Fatalf("can't find message for message_token '%s'", messageToken)
	}

	return
}

func (database *OneTimeShareDb) ClearExpiredMessages(limitTimestamp int64) {
	database.mutex.Lock()
	defer database.mutex.Unlock()

	// zero means the message never expires
	database.db.Exec("DELETE FROM messages WHERE expire_timestamp>0 AND expire_timestamp<?", limitTimestamp)
}
