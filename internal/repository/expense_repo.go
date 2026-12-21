package repository

import (
	"database/sql"
	"errors"
	"fmt"

	"the_best_server.com/traking-expenses-server/internal/models"
)

type ExpenseFilter struct {
	CategoryID int64
	From       string
	To         string
}

type ExpenseRepository struct {
	db *sql.DB
}

func NewExpenseRepository(db *sql.DB) *ExpenseRepository {
	return &ExpenseRepository{db: db}
}

func (r *ExpenseRepository) GetAllCategories() ([]models.Category, error) {
	rows, err := r.db.Query(`SELECT id, name FROM categories ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("select categories: %w", err)
	}
	defer rows.Close()

	cats := make([]models.Category, 0)
	for rows.Next() {
		var c models.Category
		if err := rows.Scan(&c.ID, &c.Name); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		cats = append(cats, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("categories rows error: %w", err)
	}
	return cats, nil
}

func (r *ExpenseRepository) Create(e *models.Expense) (int64, error) {
	res, err := r.db.Exec(
		`INSERT INTO expenses (amount, description, date, category_id, user_id)
		 VALUES (?, ?, ?, ?, ?)`,
		e.Amount, e.Description, e.Date, e.CategoryID, e.UserID,
	)
	if err != nil {
		return 0, fmt.Errorf("insert expense: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("last insert id: %w", err)
	}
	e.ID = id
	return id, nil
}

func (r *ExpenseRepository) GetAll(userID int64, f ExpenseFilter) ([]models.Expense, error) {
	query := `
		SELECT e.id, e.amount, e.description, e.date,
		       COALESCE(e.category_id, 0),
		       COALESCE(c.name, 'Без категории'),
		       e.user_id
		FROM expenses e
		LEFT JOIN categories c ON e.category_id = c.id
		WHERE e.user_id = ?
	`
	args := []any{userID}

	if f.CategoryID > 0 {
		query += " AND e.category_id = ?"
		args = append(args, f.CategoryID)
	}
	if f.From != "" {
		query += " AND e.date >= ?"
		args = append(args, f.From)
	}
	if f.To != "" {
		query += " AND e.date <= ?"
		args = append(args, f.To)
	}

	query += " ORDER BY e.date DESC, e.id DESC"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("select expenses: %w", err)
	}
	defer rows.Close()

	expenses := make([]models.Expense, 0)
	for rows.Next() {
		var e models.Expense
		if err := rows.Scan(
			&e.ID, &e.Amount, &e.Description, &e.Date,
			&e.CategoryID, &e.CategoryName, &e.UserID,
		); err != nil {
			return nil, fmt.Errorf("scan expense: %w", err)
		}
		expenses = append(expenses, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error: %w", err)
	}
	return expenses, nil
}

func (r *ExpenseRepository) GetByID(id, userID int64) (models.Expense, error) {
	var e models.Expense
	err := r.db.QueryRow(`
		SELECT e.id, e.amount, e.description, e.date,
		       COALESCE(e.category_id, 0),
		       COALESCE(c.name, 'Без категории'),
		       e.user_id
		FROM expenses e
		LEFT JOIN categories c ON e.category_id = c.id
		WHERE e.id = ? AND e.user_id = ?
	`, id, userID).Scan(
		&e.ID, &e.Amount, &e.Description, &e.Date,
		&e.CategoryID, &e.CategoryName, &e.UserID,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Expense{}, sql.ErrNoRows
		}
		return models.Expense{}, fmt.Errorf("get expense by id: %w", err)
	}
	return e, nil
}

func (r *ExpenseRepository) Update(e *models.Expense) error {
	res, err := r.db.Exec(
		`UPDATE expenses
		 SET amount = ?, description = ?, date = ?, category_id = ?
		 WHERE id = ? AND user_id = ?`,
		e.Amount, e.Description, e.Date, e.CategoryID, e.ID, e.UserID,
	)
	if err != nil {
		return fmt.Errorf("update expense: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r *ExpenseRepository) Delete(id, userID int64) error {
	res, err := r.db.Exec(
		`DELETE FROM expenses WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	if err != nil {
		return fmt.Errorf("delete expense: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r *ExpenseRepository) GetStatsByCategory(userID int64, from, to string) ([]models.CategoryStat, error) {
	query := `
		SELECT COALESCE(c.name, 'Без категории') AS category,
		       SUM(e.amount) AS total
		FROM expenses e
		LEFT JOIN categories c ON e.category_id = c.id
		WHERE e.user_id = ?
	`
	args := []any{userID}

	if from != "" {
		query += " AND e.date >= ?"
		args = append(args, from)
	}
	if to != "" {
		query += " AND e.date <= ?"
		args = append(args, to)
	}

	query += `
		GROUP BY e.category_id, c.name
		ORDER BY total DESC
	`

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("stats by category: %w", err)
	}
	defer rows.Close()

	stats := make([]models.CategoryStat, 0)
	for rows.Next() {
		var s models.CategoryStat
		if err := rows.Scan(&s.Category, &s.Total); err != nil {
			return nil, fmt.Errorf("scan category stat: %w", err)
		}
		stats = append(stats, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("category stats rows error: %w", err)
	}
	return stats, nil
}

func (r *ExpenseRepository) GetStatsByMonth(userID int64, year string) ([]models.MonthStat, error) {
	query := `
		SELECT substr(e.date, 6, 2) AS month,
		       SUM(e.amount) AS total
		FROM expenses e
		WHERE e.user_id = ?
	`
	args := []any{userID}

	if year != "" {
		query += " AND substr(e.date, 1, 4) = ?"
		args = append(args, year)
	}

	query += `
		GROUP BY substr(e.date, 6, 2)
		ORDER BY month
	`

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("stats by month: %w", err)
	}
	defer rows.Close()

	stats := make([]models.MonthStat, 0)
	for rows.Next() {
		var s models.MonthStat
		if err := rows.Scan(&s.Month, &s.Total); err != nil {
			return nil, fmt.Errorf("scan month stat: %w", err)
		}
		stats = append(stats, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("month stats rows error: %w", err)
	}
	return stats, nil
}
