package worker

import (
	"strings"
	"time"

	"github.com/gocolly/colly"
	"github.com/k46vwczbbr-alt/go-parser-books/entity"
	"github.com/k46vwczbbr-alt/go-parser-books/pkg/cache"
	"github.com/k46vwczbbr-alt/go-parser-books/pkg/metrics"
	"github.com/k46vwczbbr-alt/go-parser-books/stats"
	"go.uber.org/zap"
)

type Category = entity.Category
type Recipe = entity.Recipe

// CategoryParser отвечает за логику парсинга категорий
type CategoryParser struct {
	Collector *colly.Collector
	Logger    *zap.Logger
	Limiter   *RateLimiter
	timeout   time.Duration
	Cache     *cache.MemoryCache
	st        *stats.ParserStats
}

// NewCategoryParser создает новый экземпляр CategoryParser
func NewCategoryParser(logger *zap.Logger, rps int, timeout time.Duration, cache *cache.MemoryCache, st *stats.ParserStats) *CategoryParser {
	collector := colly.NewCollector()
	collector.SetRequestTimeout(timeout)
	collector.IgnoreRobotsTxt = true

	collector.OnRequest(func(r *colly.Request) {
		metrics.RequestCounter.Inc()
	})

	return &CategoryParser{
		Collector: collector,
		Logger:    logger,
		Limiter:   NewRateLimiter(rps),
		timeout:   timeout,
		Cache:     cache,
		st:        st,
	}
}

func (p *CategoryParser) ParseCategories(categoryQueue chan<- entity.Category) error {
	start := time.Now()

	p.Collector.OnHTML(".side_categories ul.nav-list li a", func(e *colly.HTMLElement) {
		href := e.Attr("href")
		if !strings.Contains(href, "catalogue/category/books/") {
			return
		}

		name := strings.TrimSpace(e.Text)

		// Сайт содержит постороннюю ссылку "Add a comment" прямо в сайдбаре
		// с подходящим href — отфильтровываем её по точному тексту
		if strings.EqualFold(name, "add a comment") {
			return
		}

		if p.Cache.Exists(name) {
			p.Logger.Info("Category already cached, skipping", zap.String("Name", name))
			return
		}

		category := entity.Category{
			Name: name,
			Href: e.Request.AbsoluteURL(href),
		}

		category.Normalize()

		if err := category.Validate(); err != nil {
			p.Logger.Error("Invalid category data", zap.Error(err))
			return
		}

		p.Cache.Set(name)

		// Статистика: категория успешно распознана
		p.st.AddCategory()

		p.Logger.Info("Category found", zap.String("Name", category.Name))
		categoryQueue <- category
	})

	err := p.Collector.Visit("https://books.toscrape.com/")

	// Длительность всего парсинга категорий — одна "задача"
	if err == nil {
		p.st.AddSuccessfulTask(time.Since(start))
	}

	close(categoryQueue)
	return err
}

// CategoryWorker управляет парсингом категорий
type CategoryWorker struct {
	Parser *CategoryParser
	logger *zap.Logger
	st     *stats.ParserStats
}

// NewCategoryWorker создает новый экземпляр CategoryWorker
func NewCategoryWorker(logger *zap.Logger, rps float64, timeout time.Duration, cache *cache.MemoryCache, st *stats.ParserStats) *CategoryWorker {
	parser := NewCategoryParser(logger, int(rps), timeout, cache, st)
	return &CategoryWorker{
		Parser: parser,
		logger: logger,
		st:     st,
	}
}

// Start запускает воркер для парсинга категорий и отправляет их в канал
func (w *CategoryWorker) Start(categoryQueue chan<- entity.Category) error {
	err := w.Parser.ParseCategories(categoryQueue)
	if err != nil {
		w.Parser.Logger.Error("Failed to parse categories", zap.Error(err))
		return err
	}
	return nil
}
