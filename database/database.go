package database

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k46vwczbbr-alt/go-parser-books/entity"
)

// maxRowsPerBatch — максимум строк в одном батч-INSERT.
// У PostgreSQL жёсткий лимит: 65535 параметров на запрос,
// при 2 колонках на строку потолок — 32767 строк. Берём запас.
const maxRowsPerBatch = 1000

// DBService предоставляет доступ к методам работы с базой данных
type DBService struct {
	Pool             *pgxpool.Pool
	CategorySaveChan chan []entity.Category
	RecipeSaveChan   chan []entity.Recipe
}

// NewDBService инициализирует соединение с базой данных PostgreSQL и каналы для асинхронного сохранения данных
func NewDBService(connString string) (*DBService, error) {
	pool, err := pgxpool.New(context.Background(), connString)
	if err != nil {
		return nil, err
	}

	service := &DBService{
		Pool:             pool,
		CategorySaveChan: make(chan []entity.Category, 10),
		RecipeSaveChan:   make(chan []entity.Recipe, 10),
	}

	// Запуск горутин для асинхронного сохранения данных
	go service.saveCategoriesWorker()
	go service.saveRecipesWorker()

	return service, nil
}

// Close закрывает соединение с базой данных
func (db *DBService) Close() {
	if db.Pool != nil {
		db.Pool.Close()
	}
}

// saveCategoriesWorker - воркер для асинхронного сохранения категорий
func (db *DBService) saveCategoriesWorker() {
	for categories := range db.CategorySaveChan {
		ctx := context.Background()
		if err := db.SaveCategories(ctx, categories); err != nil {
			log.Printf("Failed to save categories: %v", err)
		}
	}
}

// saveRecipesWorker - воркер для асинхронного сохранения рецептов
func (db *DBService) saveRecipesWorker() {
	for recipes := range db.RecipeSaveChan {
		ctx := context.Background()
		if err := db.SaveRecipes(ctx, recipes); err != nil {
			log.Printf("Failed to save recipes: %v", err)
		}
	}
}

// insertRows выполняет один батч-INSERT: собирает VALUES (...), (...), ...
// со сквозной нумерацией плейсхолдеров $1..$N и одним Exec на всю пачку.
func insertRows(ctx context.Context, tx pgx.Tx, table string, cols []string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}

	var sb strings.Builder
	sb.WriteString("INSERT INTO " + table + " (")
	sb.WriteString(strings.Join(cols, ", "))
	sb.WriteString(") VALUES ")
	args := make([]any, 0, len(rows)*len(cols))
	n := len(cols)

	for i, row := range rows {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		for j := range row {
			if j > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(fmt.Sprintf("$%d", i*n+j+1))
		}
		sb.WriteString(")")
		args = append(args, row...)
	}

	sb.WriteString(" ON CONFLICT (href) DO NOTHING")

	_, err := tx.Exec(ctx, sb.String(), args...)
	return err
}

// SaveCategories сохраняет список категорий в базу данных батчами
func (db *DBService) SaveCategories(ctx context.Context, categories []entity.Category) error {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Нарезаем на батчи — один Exec вместо Exec на каждую категорию
	for start := 0; start < len(categories); start += maxRowsPerBatch {
		end := start + maxRowsPerBatch
		if end > len(categories) {
			end = len(categories)
		}

		rows := make([][]any, 0, end-start)
		for _, c := range categories[start:end] {
			rows = append(rows, []any{c.Name, c.Href})
		}

		if err := insertRows(ctx, tx, "categories", []string{"name", "href"}, rows); err != nil {

			return err
		}
	}

	return tx.Commit(ctx)
}

// SaveRecipes сохраняет список рецептов в базу данных батчами
func (db *DBService) SaveRecipes(ctx context.Context, recipes []entity.Recipe) error {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	for start := 0; start < len(recipes); start += maxRowsPerBatch {
		end := start + maxRowsPerBatch
		if end > len(recipes) {
			end = len(recipes)
		}

		rows := make([][]any, 0, end-start)
		for _, r := range recipes[start:end] {
			rows = append(rows, []any{r.Name, r.Href})
		}

		if err := insertRows(ctx, tx, "recipes", []string{"name", "href"}, rows); err != nil {

			return err
		}
	}

	return tx.Commit(ctx)
}

// CreateTables создаёт таблицы в базе данных.
// UNIQUE по href нужен для ON CONFLICT (href) DO NOTHING.
func (db *DBService) CreateTables(ctx context.Context) error {
	_, err := db.Pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS categories (
			id SERIAL PRIMARY KEY,
			name TEXT NOT NULL,
			href TEXT NOT NULL UNIQUE
		);

		CREATE TABLE IF NOT EXISTS recipes (
			id SERIAL PRIMARY KEY,
			name TEXT NOT NULL,
			href TEXT NOT NULL UNIQUE
		);
	`)
	return err
}
