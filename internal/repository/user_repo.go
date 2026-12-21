package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"the_best_server.com/traking-expenses-server/internal/models"
)

type UserRepository struct {
	db *sql.DB
}

func NewUserRepository(db *sql.DB) *UserRepository {
	return &UserRepository{db: db}
}

func (r *UserRepository) CreateUser(email, passwordHash string) (int64, error) {
	res, err := r.db.Exec(
		`INSERT INTO users (email, password_hash) VALUES (?, ?)`,
		email, passwordHash,
	)
	if err != nil {
		return 0, fmt.Errorf("insert user: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}
	return id, nil
}

func (r *UserRepository) GetUserByEmail(email string) (models.User, error) {
	var u models.User
	err := r.db.QueryRow(
		`SELECT id, email, password_hash FROM users WHERE email = ?`,
		email,
	).Scan(&u.ID, &u.Email, &u.PasswordHash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.User{}, sql.ErrNoRows
		}
		return models.User{}, fmt.Errorf("get user by email: %w", err)
	}
	return u, nil
}

func (r *UserRepository) CreateSession(sessionID string, userID int64, expiresAt time.Time) error {
	_, err := r.db.Exec(
		`INSERT INTO sessions (session_id, user_id, expires_at) VALUES (?, ?, ?)`,
		sessionID, userID, expiresAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func (r *UserRepository) GetSession(sessionID string) (int64, time.Time, error) {
	var userID int64
	var expiresStr string
	err := r.db.QueryRow(
		`SELECT user_id, expires_at FROM sessions WHERE session_id = ?`,
		sessionID,
	).Scan(&userID, &expiresStr)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, time.Time{}, sql.ErrNoRows
		}
		return 0, time.Time{}, fmt.Errorf("get session: %w", err)
	}
	expiresAt, err := time.Parse(time.RFC3339, expiresStr)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("parse session expires_at: %w", err)
	}
	return userID, expiresAt, nil
}

func (r *UserRepository) DeleteSession(sessionID string) error {
	_, err := r.db.Exec(`DELETE FROM sessions WHERE session_id = ?`, sessionID)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
