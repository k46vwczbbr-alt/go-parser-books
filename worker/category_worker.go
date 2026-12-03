package worker

import (
	"strings"
	"time"

	"github.com/gocolly/colly"
	"github.com/k46vwczbbr-alt/go-parser-books/entity"
	"github.com/k46vwczbbr-alt/go-parser-books/pkg/cache"
	"github.com/k46vwczbbr-alt/go-parser-books/pkg/metrics"
	"go.uber.org/zap"
)

// Алиасы для совместимости: task_controller и ResultQueue
// продолжают работать со старыми именами
type Category = entity.Category
type Recipe = entity.Recipe

// CategoryParser отвечает за логику парсинга категорий
type CategoryParser struct {
	Collector *colly.Collector
	Logger    *zap.Logger
	Limiter   *RateLimiter
	timeout   time.Duration
	Cache     *cache.MemoryCache
}

// NewCategoryParser создает новый экземпляр CategoryParser
func NewCategoryParser(logger *zap.Logger, rps int, timeout time.Duration, cache *cache.MemoryCache) *CategoryParser {
	collector := colly.NewCollector()
	collector.SetRequestTimeout(timeout) // сетевые сбои превращаем в ошибки, а не в молчаливое зависание
	collector.IgnoreRobotsTxt = true

	// Подсчёт запросов для метрик
	collector.OnRequest(func(r *colly.Request) {
		metrics.RequestCounter.Inc()
	})

	return &CategoryParser{
		Collector: collector,
		Logger:    logger,
		Limiter:   NewRateLimiter(rps),
		timeout:   timeout,
		Cache:     cache,
	}
}

// ParseCategories выполняет сбор всех категорий
func (p *CategoryParser) ParseCategories() ([]entity.Category, error) {
	var categories []entity.Category

	p.Collector.OnHTML(".side_categories ul.nav-list li a", func(e *colly.HTMLElement) {
		href := e.Attr("href")
		if !strings.Contains(href, "catalogue/category/books/") {
			return // пропускаем служебные ссылки вроде "Books" из шапки
		}

		// Текст ссылки вида "Travel  (107)" — убираем счётчик в скобках
		name := strings.TrimSpace(e.Text)
		if idx := strings.Index(name, "("); idx > 0 {
			name = strings.TrimSpace(name[:idx])
		}

		// Проверка через кеш, была ли категория уже обработана
		if p.Cache.Exists(name) {
			p.Logger.Info("Category already cached, skipping", zap.String("Name", name))
			return
		}

		category := entity.Category{
			Name: name,
			Href: e.Request.AbsoluteURL(href), // относительную ссылку делаем абсолютной
		}

		// Нормализация данных категории
		category.Normalize()

		// Валидация категории
		if err := category.Validate(); err != nil {
			p.Logger.Error("Invalid category data", zap.Error(err))
			return
		}

		// Добавление в кеш
		p.Cache.Set(name)

		p.Logger.Info("Category found", zap.String("Name", category.Name))
		categories = append(categories, category)
	})

	// URL для парсинга
	err := p.Collector.Visit("https://books.toscrape.com/")
	if err != nil {
		return nil, err
	}

	return categories, nil
}

// CategoryWorker управляет парсингом категорий
type CategoryWorker struct {
	Parser *CategoryParser
}

// NewCategoryWorker создает новый экземпляр CategoryWorker
func NewCategoryWorker(logger *zap.Logger, rps int, timeout time.Duration, cache *cache.MemoryCache) *CategoryWorker {
	parser := NewCategoryParser(logger, rps, timeout, cache)
	return &CategoryWorker{Parser: parser}
}

// Start запускает воркер для парсинга категорий
func (w *CategoryWorker) Start() ([]entity.Category, error) {
	categories, err := w.Parser.ParseCategories()
	if err != nil {
		w.Parser.Logger.Error("Failed to parse categories", zap.Error(err))
		return nil, err
	}
	return categories, nil
}
