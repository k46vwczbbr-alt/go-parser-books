package worker

import (
	"sync"
	"time"

	"github.com/gocolly/colly"
	"github.com/k46vwczbbr-alt/go-parser-books/entity"
	"github.com/k46vwczbbr-alt/go-parser-books/stats"
	"go.uber.org/zap"
)

// RecipeParser отвечает за логику парсинга книг по категориям
type RecipeParser struct {
	Logger     *zap.Logger
	Limiter    *RateLimiter // общий лимитер: один на весь пул воркеров
	maxRecipes int
	timeout    time.Duration
	st         *stats.ParserStats
}

// NewRecipeWorker создает новый экземпляр RecipeWorker.
// limiter передается снаружи — он общий для всех воркеров пула,
// поэтому суммарная нагрузка на сайт равна rps, а не rps × количество воркеров.
func NewRecipeWorker(logger *zap.Logger, maxRecipes int, timeout time.Duration, st *stats.ParserStats, limiter *RateLimiter) *RecipeWorker {
	rwMutex := &sync.RWMutex{}
	return &RecipeWorker{
		Parser:    NewRecipeParser(logger, maxRecipes, timeout, st, limiter),
		DataMutex: rwMutex,
		Cond:      sync.NewCond(rwMutex),
		st:        st,
	}
}

// RecipeWorker управляет парсингом книг с использованием sync.RWMutex и sync.Cond
type RecipeWorker struct {
	Parser         *RecipeParser
	ProcessedCount int           // общий счётчик обработанных рецептов
	DataMutex      *sync.RWMutex // блокировка для чтения/записи счётчика
	Cond           *sync.Cond    // условная переменная для ожидания цели
	st             *stats.ParserStats
}

// NewRecipeParser создает новый экземпляр RecipeParser
func NewRecipeParser(logger *zap.Logger, maxRecipes int, timeout time.Duration, st *stats.ParserStats, limiter *RateLimiter) *RecipeParser {
	return &RecipeParser{
		Logger:     logger,
		Limiter:    limiter,
		maxRecipes: maxRecipes,
		timeout:    timeout,
		st:         st,
	}
}

// ParseRecipes парсит книги для заданной категории
func (p *RecipeParser) ParseRecipes(category entity.Category) ([]entity.Recipe, error) {
	var recipes []entity.Recipe
	start := time.Now()

	p.Limiter.TakeToken() // Ограничение скорости запросов

	// Свежий коллектор на каждый вызов. Clone в colly v1.2.0 разделяет
	// внутреннее состояние между копиями (срезы обработчиков, карту
	// посещённых URL) — при параллельной работе воркеров это даёт гонку.
	collector := colly.NewCollector()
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

		// Считаем только валидные книги
		p.st.AddRecipe()

		p.Logger.Info("Recipe found", zap.String("Name", recipe.Name))
		recipes = append(recipes, recipe)
	})

	// URL для парсинга — category.Href уже абсолютный, без конкатенации
	err := collector.Visit(category.Href)
	if err != nil {
		return nil, err
	}

	// Задача категории успешно завершена — фиксируем длительность
	p.st.AddSuccessfulTask(time.Since(start))

	return recipes, nil
}

// ProcessTasks запускает воркер для обработки задач из канала TaskQueue
// и отправки результатов в ResultQueue
func (w *RecipeWorker) ProcessTasks(taskQueue chan Task, resultQueue chan Result) {
	for task := range taskQueue {
		if task.Type == "recipe" && task.Category != nil {
			recipes, err := w.Parser.ParseRecipes(*task.Category)
			if err != nil {
				w.Parser.Logger.Error("Failed to parse recipes", zap.String("category", task.Category.Name), zap.Error(err))
				w.st.AddFailedTask() // провал всей задачи: повторов пока нет, выбрасываем
				continue
			}

			// Обновляем счётчик обработанных рецептов безопасно
			w.IncrementProcessedCount(len(recipes))

			// Отправляем результаты в канал
			resultQueue <- Result{
				TaskID:  task.ID,
				Recipes: recipes,
			}
		}
	}
}

// GetProcessedCount безопасно возвращает количество обработанных рецептов
func (w *RecipeWorker) GetProcessedCount() int {
	w.DataMutex.RLock() // читателей может быть много одновременно
	defer w.DataMutex.RUnlock()
	return w.ProcessedCount
}

// IncrementProcessedCount увеличивает счетчик и будит ожидающих
func (w *RecipeWorker) IncrementProcessedCount(count int) {
	w.DataMutex.Lock() // записчик всегда один
	defer w.DataMutex.Unlock()
	w.ProcessedCount += count
	w.Cond.Signal() // сообщаем горутинам в WaitForProcessedCount, что данные обновились
}

// WaitForProcessedCount блокирует горутину, пока счётчик не достигнет target
func (w *RecipeWorker) WaitForProcessedCount(target int) {
	w.DataMutex.Lock()
	defer w.DataMutex.Unlock()
	for w.ProcessedCount < target {
		w.Cond.Wait() // отпускает блокировку и засыпает до очередного Signal
	}
}
