package handlers

import (
	"crypto/rand"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"errors"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"the_best_server.com/traking-expenses-server/internal/models"
	"the_best_server.com/traking-expenses-server/internal/repository"
)

const sessionDuration = 24 * time.Hour

type Handler struct {
	repo          *repository.ExpenseRepository
	userRepo      *repository.UserRepository
	sessionSecret []byte
}

func New(repo *repository.ExpenseRepository, userRepo *repository.UserRepository, sessionSecret []byte) *Handler {
	return &Handler{
		repo:          repo,
		userRepo:      userRepo,
		sessionSecret: sessionSecret,
	}
}

type FilterData struct {
	CategoryID int64
	From       string
	To         string
}

type PageData struct {
	Title      string
	Expenses   []models.Expense
	Categories []models.Category
	Expense    models.Expense
	Filter     FilterData
	IsAuth     bool
	Email      string
	Error      string
	Message    string

	FormAmount      string
	FormDescription string
	FormDate        string
	FormCategoryID  int64
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /register", h.RegisterPage)
	mux.HandleFunc("POST /register", h.RegisterSubmit)
	mux.HandleFunc("GET /login", h.LoginPage)
	mux.HandleFunc("POST /login", h.LoginSubmit)
	mux.HandleFunc("POST /logout", h.Logout)
	mux.Handle("GET /about", h.OptionalAuth(http.HandlerFunc(h.About)))
	mux.HandleFunc("GET /ping", h.Ping)
	mux.HandleFunc("GET /panic", h.PanicDemo)

	mux.Handle("GET /{$}", h.AuthMiddleware(http.HandlerFunc(h.Home)))
	mux.Handle("POST /expenses", h.AuthMiddleware(http.HandlerFunc(h.CreateExpense)))
	mux.Handle("GET /expenses/{id}/edit", h.AuthMiddleware(http.HandlerFunc(h.EditExpenseForm)))
	mux.Handle("POST /expenses/{id}/update", h.AuthMiddleware(http.HandlerFunc(h.UpdateExpense)))
	mux.Handle("POST /expenses/{id}/delete", h.AuthMiddleware(http.HandlerFunc(h.DeleteExpense)))

	mux.Handle("GET /stats", h.AuthMiddleware(http.HandlerFunc(h.StatsPage)))
	mux.Handle("GET /api/stats/by-category", h.AuthMiddleware(http.HandlerFunc(h.APIStatsByCategory)))
	mux.Handle("GET /api/stats/by-month", h.AuthMiddleware(http.HandlerFunc(h.APIStatsByMonth)))
	mux.Handle("GET /expenses/export", h.AuthMiddleware(http.HandlerFunc(h.ExportExpensesCSV)))

	mux.HandleFunc("/", h.NotFound)
}

func (h *Handler) render(w http.ResponseWriter, page string, data PageData) {
	h.renderStatus(w, http.StatusOK, page, data)
}

func (h *Handler) renderStatus(w http.ResponseWriter, status int, page string, data PageData) {
	ts, err := template.ParseFiles(
		"web/templates/layout.html",
		"web/templates/"+page,
	)
	if err != nil {
		log.Printf("template parse error: %v", err)
		http.Error(w, "Внутренняя ошибка сервера", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := ts.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("template execute error: %v", err)
	}
}

func (h *Handler) NotFound(w http.ResponseWriter, r *http.Request) {
	_, isAuth := GetUserID(r.Context())
	h.renderStatus(w, http.StatusNotFound, "404.html", PageData{
		Title:  "404 - Страница не найдена",
		IsAuth: isAuth,
	})
}

func (h *Handler) InternalError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("internal error: %v", err)
	_, isAuth := GetUserID(r.Context())
	h.renderStatus(w, http.StatusInternalServerError, "500.html", PageData{
		Title:  "500 - Внутренняя ошибка сервера",
		IsAuth: isAuth,
	})
}

func (h *Handler) PanicDemo(w http.ResponseWriter, r *http.Request) {
	panic("искусственная паника для проверки RecoveryMiddleware")
}

func parseID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func parseCategoryID(r *http.Request) (int64, error) {
	catStr := strings.TrimSpace(r.FormValue("category_id"))
	id, err := strconv.ParseInt(catStr, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid category")
	}
	return id, nil
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "session_id",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

func generateSessionID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (h *Handler) RegisterPage(w http.ResponseWriter, r *http.Request) {
	h.render(w, "register.html", PageData{
		Title:  "Регистрация",
		IsAuth: false,
	})
}

var (
	reLower   = regexp.MustCompile(`[a-zа-я]`)
	reUpper   = regexp.MustCompile(`[A-ZА-Я]`)
	reDigit   = regexp.MustCompile(`\d`)
	reSpecial = regexp.MustCompile(`[^A-Za-zА-Яа-я0-9\s]`)
)

func validatePassword(password string) string {
	if utf8.RuneCountInString(password) < 8 {
		return "Пароль должен быть не короче 8 символов."
	}
	if !reLower.MatchString(password) {
		return "Пароль должен содержать хотя бы одну строчную букву."
	}
	if !reUpper.MatchString(password) {
		return "Пароль должен содержать хотя бы одну заглавную букву."
	}
	if !reDigit.MatchString(password) {
		return "Пароль должен содержать хотя бы одну цифру."
	}
	if !reSpecial.MatchString(password) {
		return "Пароль должен содержать хотя бы один специальный символ."
	}
	return ""
}

func (h *Handler) RegisterSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "400 Bad Request", http.StatusBadRequest)
		return
	}
	email := strings.TrimSpace(strings.ToLower(r.FormValue("email")))
	password := r.FormValue("password")

	if email == "" || !strings.Contains(email, "@") {
		h.render(w, "register.html", PageData{
			Title: "Регистрация",
			Email: email,
			Error: "Укажите корректный email.",
		})
		return
	}

	if msg := validatePassword(password); msg != "" {
		h.render(w, "register.html", PageData{
			Title: "Регистрация",
			Email: email,
			Error: msg,
		})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "Ошибка хеширования пароля", http.StatusInternalServerError)
		return
	}

	_, err = h.userRepo.CreateUser(email, string(hash))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			h.render(w, "register.html", PageData{
				Title: "Регистрация",
				Email: email,
				Error: "Пользователь с таким email уже существует.",
			})
			return
		}
		http.Error(w, "Ошибка регистрации: "+err.Error(), http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/login?registered=1", http.StatusSeeOther)
}

func (h *Handler) LoginPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	data := PageData{
		Title:  "Вход",
		IsAuth: false,
	}
	if q.Get("registered") == "1" {
		data.Message = "Регистрация прошла успешно. Теперь войдите."
	}
	if q.Get("expired") == "1" {
		data.Error = "Сессия истекла. Войдите заново."
	}
	h.render(w, "login.html", data)
}

func (h *Handler) LoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "400 Bad Request", http.StatusBadRequest)
		return
	}
	email := strings.TrimSpace(strings.ToLower(r.FormValue("email")))
	password := r.FormValue("password")

	user, err := h.userRepo.GetUserByEmail(email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.render(w, "login.html", PageData{
				Title: "Вход",
				Email: email,
				Error: "Неверный email или пароль.",
			})
			return
		}
		http.Error(w, "Ошибка входа", http.StatusInternalServerError)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		h.render(w, "login.html", PageData{
			Title: "Вход",
			Email: email,
			Error: "Неверный email или пароль.",
		})
		return
	}

	sessionID, err := generateSessionID()
	if err != nil {
		http.Error(w, "Ошибка генерации сессии", http.StatusInternalServerError)
		return
	}

	expiresAt := time.Now().Add(sessionDuration)
	if err := h.userRepo.CreateSession(sessionID, user.ID, expiresAt); err != nil {
		http.Error(w, "Ошибка сохранения сессии", http.StatusInternalServerError)
		return
	}

	signed := h.signSessionID(sessionID)
	http.SetCookie(w, &http.Cookie{
		Name:     "session_id",
		Value:    signed,
		Path:     "/",
		HttpOnly: true,
		Expires:  expiresAt,
		MaxAge:   int(sessionDuration.Seconds()),
		SameSite: http.SameSiteLaxMode,
	})

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("session_id"); err == nil && cookie.Value != "" {
		if sessionID, ok := h.verifySessionCookie(cookie.Value); ok {
			_ = h.userRepo.DeleteSession(sessionID)
		}
	}
	clearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	userID, _ := GetUserID(r.Context())

	q := r.URL.Query()
	filter := repository.ExpenseFilter{
		From: strings.TrimSpace(q.Get("from")),
		To:   strings.TrimSpace(q.Get("to")),
	}
	if catStr := strings.TrimSpace(q.Get("category")); catStr != "" {
		if id, err := strconv.ParseInt(catStr, 10, 64); err == nil && id > 0 {
			filter.CategoryID = id
		}
	}

	expenses, err := h.repo.GetAll(userID, filter)
	if err != nil {
		h.InternalError(w, r, err)
		return
	}

	categories, err := h.repo.GetAllCategories()
	if err != nil {
		h.InternalError(w, r, err)
		return
	}

	h.render(w, "index.html", PageData{
		Title:      "Список трат",
		Expenses:   expenses,
		Categories: categories,
		IsAuth:     true,
		Filter: FilterData{
			CategoryID: filter.CategoryID,
			From:       filter.From,
			To:         filter.To,
		},
	})
}

func (h *Handler) About(w http.ResponseWriter, r *http.Request) {
	_, isAuth := GetUserID(r.Context())
	h.render(w, "about.html", PageData{
		Title:  "О проекте",
		IsAuth: isAuth,
	})
}

func (h *Handler) Ping(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("pong\n"))
}

func (h *Handler) CreateExpense(w http.ResponseWriter, r *http.Request) {
	userID, _ := GetUserID(r.Context())

	if err := r.ParseForm(); err != nil {
		h.InternalError(w, r, err)
		return
	}

	exp, categoryID, errs := validateExpenseInput(r)
	if len(errs) > 0 {
		categories, err := h.repo.GetAllCategories()
		if err != nil {
			h.InternalError(w, r, err)
			return
		}
		expenses, err := h.repo.GetAll(userID, repository.ExpenseFilter{})
		if err != nil {
			h.InternalError(w, r, err)
			return
		}

		h.renderStatus(w, http.StatusBadRequest, "index.html", PageData{
			Title:           "Список трат",
			Expenses:        expenses,
			Categories:      categories,
			IsAuth:          true,
			Error:           strings.Join(errs, " "),
			FormAmount:      strings.TrimSpace(r.FormValue("amount")),
			FormDescription: strings.TrimSpace(r.FormValue("description")),
			FormDate:        strings.TrimSpace(r.FormValue("date")),
			FormCategoryID:  categoryID,
		})
		return
	}

	exp.UserID = userID
	if _, err := h.repo.Create(&exp); err != nil {
		h.InternalError(w, r, err)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) EditExpenseForm(w http.ResponseWriter, r *http.Request) {
	userID, _ := GetUserID(r.Context())
	id, err := parseID(r)
	if err != nil {
		h.NotFound(w, r)
		return
	}

	exp, err := h.repo.GetByID(id, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.NotFound(w, r)
			return
		}
		h.InternalError(w, r, err)
		return
	}

	categories, err := h.repo.GetAllCategories()
	if err != nil {
		h.InternalError(w, r, err)
		return
	}

	h.render(w, "edit.html", PageData{
		Title:           "Редактирование траты",
		Expense:         exp,
		Categories:      categories,
		IsAuth:          true,
		FormAmount:      strconv.FormatFloat(exp.Amount, 'f', 2, 64),
		FormDescription: exp.Description,
		FormDate:        exp.Date,
		FormCategoryID:  exp.CategoryID,
	})
}

func (h *Handler) UpdateExpense(w http.ResponseWriter, r *http.Request) {
	userID, _ := GetUserID(r.Context())
	id, err := parseID(r)
	if err != nil {
		h.NotFound(w, r)
		return
	}

	if err := r.ParseForm(); err != nil {
		h.InternalError(w, r, err)
		return
	}

	exp, categoryID, errs := validateExpenseInput(r)
	exp.ID = id
	exp.UserID = userID

	if len(errs) > 0 {
		categories, err := h.repo.GetAllCategories()
		if err != nil {
			h.InternalError(w, r, err)
			return
		}
		h.renderStatus(w, http.StatusBadRequest, "edit.html", PageData{
			Title:           "Редактирование траты",
			Expense:         exp,
			Categories:      categories,
			IsAuth:          true,
			Error:           strings.Join(errs, " "),
			FormAmount:      strings.TrimSpace(r.FormValue("amount")),
			FormDescription: strings.TrimSpace(r.FormValue("description")),
			FormDate:        strings.TrimSpace(r.FormValue("date")),
			FormCategoryID:  categoryID,
		})
		return
	}

	if err := h.repo.Update(&exp); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.NotFound(w, r)
			return
		}
		h.InternalError(w, r, err)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) DeleteExpense(w http.ResponseWriter, r *http.Request) {
	userID, _ := GetUserID(r.Context())
	id, err := parseID(r)
	if err != nil {
		h.NotFound(w, r)
		return
	}

	if err := h.repo.Delete(id, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			h.NotFound(w, r)
			return
		}
		h.InternalError(w, r, err)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) StatsPage(w http.ResponseWriter, r *http.Request) {
	h.render(w, "stats.html", PageData{
		Title:  "Статистика",
		IsAuth: true,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, `{"error":"failed to encode json"}`, http.StatusInternalServerError)
	}
}

func (h *Handler) APIStatsByCategory(w http.ResponseWriter, r *http.Request) {
	userID, ok := GetUserID(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	q := r.URL.Query()
	from := strings.TrimSpace(q.Get("from"))
	to := strings.TrimSpace(q.Get("to"))

	stats, err := h.repo.GetStatsByCategory(userID, from, to)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (h *Handler) APIStatsByMonth(w http.ResponseWriter, r *http.Request) {
	userID, ok := GetUserID(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}

	year := strings.TrimSpace(r.URL.Query().Get("year"))
	if year == "" {
		year = time.Now().Format("2006")
	}

	stats, err := h.repo.GetStatsByMonth(userID, year)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func validateExpenseInput(r *http.Request) (models.Expense, int64, []string) {
	rawAmount := strings.TrimSpace(r.FormValue("amount"))
	desc := strings.TrimSpace(r.FormValue("description"))
	date := strings.TrimSpace(r.FormValue("date"))
	catStr := strings.TrimSpace(r.FormValue("category_id"))

	var errs []string

	amount, err := strconv.ParseFloat(rawAmount, 64)
	if rawAmount == "" {
		errs = append(errs, "Укажите сумму.")
	} else if err != nil {
		errs = append(errs, "Сумма должна быть числом.")
	} else if amount <= 0 {
		errs = append(errs, "Сумма должна быть положительным числом больше 0.")
	} else if amount > 1e12 {
		errs = append(errs, "Сумма слишком велика.")
	}

	if desc == "" {
		errs = append(errs, "Укажите описание траты.")
	} else if len([]rune(desc)) > 255 {
		errs = append(errs, "Описание не должно превышать 255 символов.")
	}

	if date == "" {
		errs = append(errs, "Укажите дату.")
	} else if _, err := time.Parse("2006-01-02", date); err != nil {
		errs = append(errs, "Дата должна быть в формате ГГГГ-ММ-ДД.")
	}

	var categoryID int64
	if catStr == "" {
		errs = append(errs, "Выберите категорию.")
	} else {
		id, err := strconv.ParseInt(catStr, 10, 64)
		if err != nil || id <= 0 {
			errs = append(errs, "Некорректная категория.")
		} else {
			categoryID = id
		}
	}

	exp := models.Expense{
		Amount:      amount,
		Description: desc,
		Date:        date,
		CategoryID:  categoryID,
	}
	return exp, categoryID, errs
}

func (h *Handler) ExportExpensesCSV(w http.ResponseWriter, r *http.Request) {
	userID, ok := GetUserID(r.Context())
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	expenses, err := h.repo.GetAll(userID, repository.ExpenseFilter{})
	if err != nil {
		h.InternalError(w, r, err)
		return
	}

	filename := fmt.Sprintf("expenses_%s.csv", time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))

	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	defer cw.Flush()

	_ = cw.Write([]string{"ID", "Дата", "Категория", "Описание", "Сумма"})
	for _, e := range expenses {
		_ = cw.Write([]string{
			strconv.FormatInt(e.ID, 10),
			e.Date,
			e.CategoryName,
			e.Description,
			strconv.FormatFloat(e.Amount, 'f', 2, 64),
		})
	}
}
