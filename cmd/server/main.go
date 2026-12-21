package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/joho/godotenv"
	_ "modernc.org/sqlite"

	"the_best_server.com/traking-expenses-server/internal/handlers"
	"the_best_server.com/traking-expenses-server/internal/repository"
)

func columnExists(db *sql.DB, table, column string) (bool, error) {
	var count int
	err := db.QueryRow(
		`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`,
		table, column,
	).Scan(&count)
	return count > 0, err
}

func applyMigrations(db *sql.DB) error {
	initSQL, err := os.ReadFile("migrations/001_init.sql")
	if err != nil {
		return err
	}
	if _, err := db.Exec(string(initSQL)); err != nil {
		return err
	}

	hasCat, err := columnExists(db, "expenses", "category_id")
	if err != nil {
		return err
	}
	if !hasCat {
		alterCat, err := os.ReadFile("migrations/002_add_category_to_expenses.sql")
		if err != nil {
			return err
		}
		if _, err := db.Exec(string(alterCat)); err != nil {
			return err
		}
	}

	authSQL, err := os.ReadFile("migrations/003_auth.sql")
	if err != nil {
		return err
	}
	hasUser, err := columnExists(db, "expenses", "user_id")
	if err != nil {
		return err
	}
	if !hasUser {
		if _, err := db.Exec(string(authSQL)); err != nil {
			return err
		}
	} else {
		if _, err := db.Exec(`
			CREATE TABLE IF NOT EXISTS users (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				email TEXT NOT NULL UNIQUE,
				password_hash TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS sessions (
				session_id TEXT PRIMARY KEY,
				user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				expires_at TEXT NOT NULL
			);
		`); err != nil {
			return err
		}
	}
	return nil
}

func mustEnv(key string) string {
	val := os.Getenv(key)
	if val == "" {
		log.Fatalf("Не задана обязательная переменная окружения %s (проверьте .env)", key)
	}
	return val
}

func main() {
	if err := godotenv.Load(); err != nil {
		log.Println("Файл .env не найден, используются переменные окружения системы")
	}

	port := mustEnv("SERVER_PORT")
	dbPath := mustEnv("DB_PATH")
	sessionSecret := mustEnv("SESSION_SECRET")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		log.Fatalf("Ошибка открытия БД: %v", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		log.Fatalf("БД недоступна: %v", err)
	}
	_, _ = db.Exec(`PRAGMA foreign_keys = ON`)

	if err := applyMigrations(db); err != nil {
		log.Fatalf("Ошибка выполнения миграций: %v", err)
	}

	expenseRepo := repository.NewExpenseRepository(db)
	userRepo := repository.NewUserRepository(db)
	h := handlers.New(expenseRepo, userRepo, []byte(sessionSecret))

	mux := http.NewServeMux()
	h.Register(mux)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("web/static"))))

	var handler http.Handler = mux
	handler = h.RecoveryMiddleware(handler)
	handler = handlers.LoggingMiddleware(handler)

	addr := fmt.Sprintf(":%s", port)
	log.Printf("Сервер запущен на http://localhost%s (БД: %s)\n", addr, dbPath)
	if err := http.ListenAndServe(addr, handler); err != nil {
		log.Fatalf("Ошибка запуска сервера: %v", err)
	}
}
