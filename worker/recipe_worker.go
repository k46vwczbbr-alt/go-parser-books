package worker

import (
	"time"

	"github.com/gocolly/colly"
	"github.com/k46vwczbbr-alt/go-parser-books/entity"
	"go.uber.org/zap"
)

// RecipeParser отвечает за логику парсинга книг по категориям
type RecipeParser struct {
	Collector  *colly.Collector
	Logger     *zap.Logger
	Limiter    *RateLimiter
	maxRecipes int
	timeout    time.Duration
}

// NewRecipeParser создает новый экземпляр RecipeParser
func NewRecipeParser(logger *zap.Logger, maxRecipes int, rps int, timeout time.Duration) *RecipeParser {
	collector := colly.NewCollector()
	collector.SetRequestTimeout(timeout) // сетевые сбои превращаем в ошибки, а не в молчаливое зависание
	collector.IgnoreRobotsTxt = true

	return &RecipeParser{
		Collector:  collector,
		Logger:     logger,
		Limiter:    NewRateLimiter(rps),
		maxRecipes: maxRecipes,
		timeout:    timeout,
	}
}

// ParseRecipes парсит книги для заданной категории
// ParseRecipes парсит книги для заданной категории
func (p *RecipeParser) ParseRecipes(category entity.Category) ([]entity.Recipe, error) {
	var recipes []entity.Recipe

	p.Limiter.TakeToken() // Ограничение скорости запросов

	// Свежий коллектор на каждый вызов: обработчики OnHTML накапливаются
	// на базовом коллекторе, и книги начинали бы дублироваться
	collector := p.Collector.Clone()
	collector.SetRequestTimeout(p.timeout)
	collector.IgnoreRobotsTxt = true

	collector.OnHTML("article.product_pod", func(e *colly.HTMLElement) {
		if len(recipes) >= p.maxRecipes {
			return // Прерывание парсинга, если достигнут лимит книг
		}
		// Название берём из атрибута title ссылки — это полный текст без обрезаний
		name := e.ChildAttr("h3 a", "title")
		if name == "" {
			name = e.ChildText("h3 a")
		}
		recipe := entity.Recipe{
			Name: name,
			Href: e.Request.AbsoluteURL(e.ChildAttr("h3 a", "href")),
		}

		// Нормализация данных книги
		recipe.Normalize()

		// Валидация книги
		if err := recipe.Validate(); err != nil {
			p.Logger.Error("Invalid recipe data", zap.Error(err))
			return
		}
		p.Logger.Info("Recipe found", zap.String("Name", recipe.Name))
		recipes = append(recipes, recipe)
	})

	// URL для парсинга — category.Href уже абсолютный, без конкатенации
	err := collector.Visit(category.Href)
	if err != nil {
		return nil, err
	}

	return recipes, nil
}

// RecipeWorker управляет парсингом книг
type RecipeWorker struct {
	Parser *RecipeParser
}

// NewRecipeWorker создает новый экземпляр RecipeWorker
func NewRecipeWorker(logger *zap.Logger, maxRecipes int, rps int, timeout time.Duration) *RecipeWorker {
	parser := NewRecipeParser(logger, maxRecipes, rps, timeout)
	return &RecipeWorker{Parser: parser}
}

// ProcessTasks запускает воркер для обработки задач из канала TaskQueue и отправки результатов в ResultQueue
func (w *RecipeWorker) ProcessTasks(taskQueue chan Task, resultQueue chan Result) {
	for task := range taskQueue {
		if task.Type == "recipe" && task.Category != nil {
			recipes, err := w.Parser.ParseRecipes(*task.Category)
			if err != nil {
				w.Parser.Logger.Error("Failed to parse recipes", zap.String("category", task.Category.Name), zap.Error(err))
				continue
			}

			// Отправляем результаты в канал
			resultQueue <- Result{
				TaskID:  task.ID,
				Recipes: recipes,
			}
		}
	}
}
