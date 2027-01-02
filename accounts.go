package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/term"
)

const accountSchema = `
CREATE TABLE IF NOT EXISTS accounts (
 username text PRIMARY KEY, admin boolean NOT NULL,
 salt bytea NOT NULL, digest bytea NOT NULL,
 revision bigint NOT NULL DEFAULT 0, failures int NOT NULL DEFAULT 0, retry_at timestamptz NOT NULL DEFAULT '-infinity'
);
CREATE TABLE IF NOT EXISTS sessions (
 token bytea PRIMARY KEY, username text NOT NULL REFERENCES accounts ON DELETE CASCADE,
 revision bigint NOT NULL, expires timestamptz NOT NULL
);`

type account struct {
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
}

var validUsername = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,47}$`)
var historyRoute = regexp.MustCompile(`^/api/devices/[0-9]+/history$`)
var hashSlots = make(chan struct{}, 3)

func passwordKey(password string, salt []byte) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(password), salt, 2, 32768, 1, 32)
}

func newPassword(password string) ([]byte, []byte, error) {
	if utf8.RuneCountInString(password) < 12 || len(password) > 1024 {
		return nil, nil, errors.New("Bitte mindestens 12 Zeichen und maximal 1024 Bytes für das Passwort verwenden.")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return salt, passwordKey(password, salt), nil
}

func adminCommand(db *sql.DB, args []string) error {
	if len(args) != 2 || args[0] != "admin" || !validUsername.MatchString(strings.ToLower(args[1])) {
		return errors.New("Aufruf: borstimon admin NAME (1–48 Zeichen, Buchstaben a–z, Ziffern, Punkt, Unterstrich und Bindestrich)")
	}
	var password string
	if term.IsTerminal(0) {
		read := func(label string) (string, error) {
			fmt.Fprint(os.Stderr, label)
			value, err := term.ReadPassword(0)
			fmt.Fprintln(os.Stderr)
			return string(value), err
		}
		first, err := read("Neues Passwort (mindestens 12 Zeichen): ")
		if err != nil {
			return err
		}
		second, err := read("Passwort wiederholen: ")
		if err != nil {
			return err
		}
		if first != second {
			return errors.New("Passwörter stimmen nicht überein")
		}
		password = first
	} else {
		input := bufio.NewScanner(os.Stdin)
		if !input.Scan() {
			return errors.New("Passwort fehlt")
		}
		password = input.Text()
	}
	salt, key, err := newPassword(password)
	if err != nil {
		return err
	}
	_, err = db.Exec(`WITH saved AS (
 INSERT INTO accounts(username,admin,salt,digest) VALUES($1,true,$2,$3)
 ON CONFLICT(username) DO UPDATE SET revision=accounts.revision+1,admin=true,salt=$2,digest=$3,failures=0,retry_at='-infinity'
 RETURNING username)
 DELETE FROM sessions USING saved WHERE sessions.username=saved.username`, strings.ToLower(args[1]), salt, key)
	if err == nil {
		fmt.Println("Administratorkonto gespeichert.")
	}
	return err
}

const cookieName = "borstimon_session"

func sessionToken(r *http.Request) []byte {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) != 64 {
		return nil
	}
	sum := sha256.Sum256([]byte(c.Value))
	return sum[:]
}

func setSession(w http.ResponseWriter, r *http.Request, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", MaxAge: age, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
}

func login(db *sql.DB, w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password string }
	if !decode(w, r, &body) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(body.Username))
	if !validUsername.MatchString(name) {
		http.Error(w, "Anmeldung fehlgeschlagen.", 401)
		return
	}
	var digest, salt []byte
	var locked bool
	user := account{Username: name}
	ctx := r.Context()
	err := db.QueryRowContext(ctx, `SELECT admin,salt,digest,retry_at>now() FROM accounts WHERE username=$1`, name).Scan(&user.Admin, &salt, &digest, &locked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, err)
		return
	}
	if locked {
		http.Error(w, "Bitte in einer Minute erneut versuchen.", 429)
		return
	}
	if subtle.ConstantTimeCompare(passwordKey(body.Password, salt), digest) != 1 {
		_, err = db.ExecContext(ctx, `UPDATE accounts SET failures=(failures+1)%5,
    retry_at=CASE WHEN failures>=4 THEN now()+interval '1 minute' ELSE retry_at END
    WHERE username=$1 AND digest=$2 AND retry_at<=now()`, name, digest)
		if err != nil {
			fail(w, err)
			return
		}
		http.Error(w, "Anmeldung fehlgeschlagen.", 401)
		return
	}
	token := make([]byte, 32)
	rand.Read(token)
	value := hex.EncodeToString(token)
	sum := sha256.Sum256([]byte(value))
	result, err := db.ExecContext(ctx, `WITH expired AS (DELETE FROM sessions WHERE expires<=now() OR token=$4),
 valid AS (UPDATE accounts SET failures=0 WHERE username=$1 AND digest=$2 AND retry_at<=now() RETURNING username,revision)
 INSERT INTO sessions(token,username,revision,expires) SELECT $3,username,revision,now()+interval '12 hours' FROM valid`, name, digest, sum[:], sessionToken(r))
	if err != nil {
		fail(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "Erneut anmelden.", 401)
		return
	}
	setSession(w, r, value, int((12 * time.Hour).Seconds()))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(user)
}

func protect(db *sql.DB, next http.Handler) http.Handler {
	slots := make(chan struct{}, 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		if path == "/api/health" && r.Method == "GET" {
			if err := db.PingContext(r.Context()); err != nil {
				fail(w, err)
				return
			}
			w.WriteHeader(204)
			return
		}
		if path == "/api/session" {
			switch r.Method {
			case "POST":
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				default:
					http.Error(w, "Anmeldung ausgelastet. Bitte erneut versuchen.", 429)
					return
				}
				login(db, w, r)
				return
			case "DELETE":
				if _, err := db.ExecContext(r.Context(), "DELETE FROM sessions WHERE token=$1", sessionToken(r)); err != nil {
					fail(w, err)
					return
				}
				setSession(w, r, "", -1)
				w.WriteHeader(204)
				return
			}
		}
		var user account
		err := db.QueryRowContext(r.Context(), `SELECT username,admin FROM sessions JOIN accounts USING(username,revision) WHERE token=$1 AND expires>now()`, sessionToken(r)).Scan(&user.Username, &user.Admin)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Bitte anmelden.", 401)
			return
		}
		if err != nil {
			fail(w, err)
			return
		}
		if path == "/api/session" && r.Method == "GET" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(user)
			return
		}
		if path == "/api/password" && r.Method == "PUT" {
			changePassword(db, user, w, r)
			return
		}
		if path == "/api/dashboard" && r.Method == "GET" {
			rowJSON(w, db.QueryRowContext(r.Context(), dashboardQuery, user.Username))
			return
		}
		if path == "/api/favorites" {
			favorite(db, user, w, r)
			return
		}
		if path == "/api/trends" && r.Method == "GET" {
			trends(db, w, r)
			return
		}
		if !user.Admin && !(r.Method == "GET" && (path == "/api/devices" || path == "/api/maps" || path == "/api/reports" || historyRoute.MatchString(path))) {
			http.Error(w, "Administratorrechte erforderlich.", 403)
			return
		}
		if path == "/api/users" {
			manageUsers(db, user, w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, user.Username)))
	})
}

func changePassword(db *sql.DB, user account, w http.ResponseWriter, r *http.Request) {
	var body struct{ Current, Password string }
	if !decode(w, r, &body) {
		return
	}
	var salt, digest []byte
	ctx := r.Context()
	err := db.QueryRowContext(ctx, "SELECT salt,digest FROM accounts WHERE username=$1", user.Username).Scan(&salt, &digest)
	if err != nil {
		fail(w, err)
		return
	}
	if subtle.ConstantTimeCompare(passwordKey(body.Current, salt), digest) != 1 {
		http.Error(w, "Bisheriges Passwort stimmt nicht.", 403)
		return
	}
	salt, key, err := newPassword(body.Password)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	result, err := db.ExecContext(ctx, `WITH revoked AS (DELETE FROM sessions WHERE username=$1)
 UPDATE accounts SET revision=revision+1,salt=$2,digest=$3 WHERE username=$1 AND digest=$4`, user.Username, salt, key, digest)
	if err != nil {
		fail(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "Konto wurde geändert. Bitte erneut anmelden.", 409)
		return
	}
	setSession(w, r, "", -1)
	w.WriteHeader(204)
}

func manageUsers(db *sql.DB, user account, w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method == "GET" {
		rowJSON(w, db.QueryRowContext(ctx, `SELECT json_agg(json_build_object('username',username,'admin',admin) ORDER BY username) FROM accounts`))
		return
	}
	var body struct {
		Username, Password string
		Admin              bool
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.ToLower(strings.TrimSpace(body.Username))
	if !validUsername.MatchString(name) {
		http.Error(w, "Ungültiger Benutzername.", 400)
		return
	}
	if name == user.Username {
		http.Error(w, "Das eigene Konto bleibt erhalten. Nutze „Passwort ändern“.", 409)
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "LOCK TABLE accounts IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		fail(w, err)
		return
	}
	var admin bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE username=$1 AND admin)", user.Username).Scan(&admin); err != nil {
		fail(w, err)
		return
	}
	if !admin {
		http.Error(w, "Administratorrechte erforderlich.", 403)
		return
	}
	var result sql.Result
	switch r.Method {
	case "POST", "PUT":
		var salt, key []byte
		if r.Method == "POST" || body.Password != "" {
			salt, key, err = newPassword(body.Password)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
		}
		if r.Method == "POST" {
			result, err = tx.ExecContext(ctx, `INSERT INTO accounts(username,admin,salt,digest) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, name, body.Admin, salt, key)
		} else {
			result, err = tx.ExecContext(ctx, `WITH revoked AS (DELETE FROM sessions WHERE username=$1)
    UPDATE accounts SET revision=revision+1,admin=$2,salt=coalesce(nullif($3::bytea,''::bytea),salt),digest=coalesce(nullif($4::bytea,''::bytea),digest),failures=0,retry_at='-infinity' WHERE username=$1`, name, body.Admin, salt, key)
		}
	case "DELETE":
		result, err = tx.ExecContext(ctx, "DELETE FROM accounts WHERE username=$1", name)
	default:
		w.WriteHeader(405)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "Konto bereits vorhanden oder nicht mehr verfügbar.", 409)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}
