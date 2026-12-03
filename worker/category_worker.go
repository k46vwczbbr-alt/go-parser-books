package worker

import (
	"strings"
	"time"

	"github.com/gocolly/colly"
	"go.uber.org/zap"
)

// Category хранит информацию о категории
type Category struct {
	Name string
	Href string
}

// CategoryParser отвечает за логику парсинга категорий
type CategoryParser struct {
	Collector *colly.Collector
	Logger    *zap.Logger
	Limiter   *RateLimiter // Добавляем лимитер
	timeout   time.Duration
}

// NewCategoryParser создает новый экземпляр CategoryParser
func NewCategoryParser(logger *zap.Logger, rps int, timeout time.Duration) *CategoryParser {
	return &CategoryParser{
		Collector: colly.NewCollector(),
		Logger:    logger,
		Limiter:   NewRateLimiter(rps),
		timeout:   timeout,
	}
}

// ParseCategories выполняет сбор всех категорий
func (p *CategoryParser) ParseCategories() ([]Category, error) {
	var categories []Category

	p.Limiter.TakeToken() // Запрашиваем токен перед выполнением запроса

	p.Collector.OnHTML(".side_categories ul.nav-list li a", func(e *colly.HTMLElement) {
		href := e.Attr("href")
		if href == "" {
			return
		}

		// Текст ссылки вида "Travel  (107)" — убираем счётчик в скобках
		name := strings.TrimSpace(e.Text)
		if idx := strings.Index(name, "("); idx > 0 {
			name = strings.TrimSpace(name[:idx])
		}

		category := Category{
			Name: name,
			Href: e.Request.AbsoluteURL(href), // относительную ссылку делаем абсолютной
		}
		p.Logger.Info("Category found", zap.String("Name", category.Name))
		categories = append(categories, category)
	})

	// URL для парсинга
	err := p.Collector.Visit("https://books.toscrape.com/")
	if err != nil {
		return nil, err
	}

	p.Logger.Info("DEBUG: after Visit", zap.Int("count", len(categories)))

	return categories, nil
}

// CategoryWorker управляет парсингом категорий
type CategoryWorker struct {
	Parser *CategoryParser
}

// NewCategoryWorker создает новый экземпляр CategoryWorker

func NewCategoryWorker(logger *zap.Logger, rps int, timeout time.Duration) *CategoryWorker {
	parser := NewCategoryParser(logger, rps, timeout)
	return &CategoryWorker{Parser: parser}
}

// Start запускает воркер для парсинга категорий
func (w *CategoryWorker) Start() ([]Category, error) {
	categories, err := w.Parser.ParseCategories()
	if err != nil {
		w.Parser.Logger.Error("Failed to parse categories", zap.Error(err))
		return nil, err
	}
	return categories, nil
}
