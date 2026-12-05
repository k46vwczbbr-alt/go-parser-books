package main

import (
	"bufio" // Для чтения команд с клавиатуры
	"fmt"
	"log" // Для ошибок загрузки конфигурации
	"os"
	"strings" // Для очистки текста
	"time"    // Для задержки между запросами

	"net/http"
	_ "net/http/pprof"

	"github.com/gocolly/colly/v2" // Веб-скрапинг
	"github.com/k46vwczbbr-alt/go-parser-books/cmd"
	"go.uber.org/zap"  // Логирование
	"gopkg.in/yaml.v3" // Чтение config/config.yaml
)

// ---------- Конфигурация ----------

// Config — общая конфигурация приложения (config/config.yaml)
type Config struct {
	Parser   ParserConfig   `yaml:"parser"`   // Настройки веб-скрапера
	Database DatabaseConfig `yaml:"database"` // Настройки подключения к БД
	Worker   WorkerConfig   `yaml:"worker"`   // Настройки фонового воркера
}

// ParserConfig — параметры парсера книг
type ParserConfig struct {
	BaseURL   string `yaml:"base_url"`   // Адрес сайта для парсинга
	MaxBooks  int    `yaml:"max_books"`  // Лимит книг на категорию
	DelaySec  int    `yaml:"delay_sec"`  // Задержка между запросами, сек
	RandomSec int    `yaml:"random_sec"` // Случайная добавка к задержке, сек
}

// DatabaseConfig — параметры подключения к PostgreSQL
type DatabaseConfig struct {
	URL string `yaml:"url"` // Строка подключения (DSN)
}

// WorkerConfig — параметры фонового обработчика задач
type WorkerConfig struct {
	Type          int `yaml:"type"`          // Тип воркера (стратегия обработки)
	MaxRecipes    int `yaml:"maxRecipes"`    // Максимум задач за один цикл
	Timeout       int `yaml:"timeout"`       // Таймаут на задачу, сек
	MaxRetries    int `yaml:"maxRetries"`    // Число повторных попыток
	RetryInterval int `yaml:"retryInterval"` // Пауза между попытками, сек
}

// LoadConfig читает YAML-файл, подставляет значения по умолчанию и проверяет их
func LoadConfig(path string) (*Config, error) {
	cfg := &Config{
		Parser: ParserConfig{
			BaseURL:   "https://books.toscrape.com/",
			MaxBooks:  10,
			DelaySec:  2,
			RandomSec: 1,
		},
		Worker: WorkerConfig{
			Type:          1,
			MaxRecipes:    20,
			Timeout:       30,
			MaxRetries:    3,
			RetryInterval: 5,
		},
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("не удалось прочитать %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("ошибка разбора %s: %w", path, err)
	}

	// Базовая проверка значений, чтобы не ловить проблемы в рантайме
	if cfg.Parser.BaseURL == "" {
		return nil, fmt.Errorf("parser.base_url не задан")
	}
	if cfg.Parser.MaxBooks <= 0 {
		return nil, fmt.Errorf("parser.max_books должен быть > 0")
	}

	return cfg, nil
}

// ---------- Модели данных ----------

// Category хранит информацию о категории книг
type Category struct {
	Name string // Название категории (например, "Science")
	Href string // Ссылка на страницу категории
}

// Book хранит информацию о книге
type Book struct {
	Title        string // Название книги
	Price        string // Цена книги
	Availability string // Наличие на складе
	Rating       string // Рейтинг (например, "Three", "Five")
	URL          string // Ссылка на страницу книги
}

// ---------- Парсер ----------

// initColly инициализирует Colly с ограничением скорости из конфига
func initColly(cfg *Config) *colly.Collector {
	c := colly.NewCollector(
		colly.AllowedDomains("books.toscrape.com"),
	)

	// Ограничиваем скорость запросов, чтобы не перегружать сайт
	c.Limit(&colly.LimitRule{
		DomainGlob:  "books.toscrape.com",
		Delay:       time.Duration(cfg.Parser.DelaySec) * time.Second,
		RandomDelay: time.Duration(cfg.Parser.RandomSec) * time.Second,
	})

	return c
}

// GetCategoryList возвращает список категорий сайта.
// Ошибки запроса пробрасываются наверх — обработчик команды run решит, что с ними делать.
func GetCategoryList(cfg *Config, logger *zap.Logger) ([]*Category, error) {
	var categories []*Category

	c := initColly(cfg)

	// Селектор ссылок категорий
	c.OnHTML(".side_categories ul li ul li a", func(e *colly.HTMLElement) {
		href := e.Attr("href")
		name := strings.TrimSpace(e.Text)
		categories = append(categories, &Category{
			Name: name,
			Href: e.Request.AbsoluteURL(href),
		})
	})

	// Ошибка запроса — не фатальна для всей категории, логируем
	c.OnError(func(r *colly.Response, err error) {
		logger.Error("Ошибка запроса категорий", zap.Error(err))
	})

	if err := c.Visit(cfg.Parser.BaseURL); err != nil {
		return nil, fmt.Errorf("не удалось открыть главную страницу: %w", err)
	}

	logger.Info("Категории получены", zap.Int("count", len(categories)))
	return categories, nil
}

// GetBookList возвращает список книг в категории, ограниченный maxBooks
func GetBookList(cfg *Config, url string, maxBooks int, logger *zap.Logger) ([]*Book, error) {
	var books []*Book
	count := 0

	c := initColly(cfg)

	// Селектор блока книги
	c.OnHTML("article.product_pod", func(e *colly.HTMLElement) {
		if count >= maxBooks {
			return
		}

		title := e.ChildAttr("h3 a", "title")
		href := e.ChildAttr("h3 a", "href")
		price := e.ChildText(".price_color")
		availability := strings.TrimSpace(e.ChildText(".availability"))

		// Рейтинг достаём из класса: <p class="star-rating Three">
		ratingClass := e.ChildAttr("p.star-rating", "class")
		rating := strings.TrimPrefix(ratingClass, "star-rating ")

		books = append(books, &Book{
			Title:        title,
			Price:        price,
			Availability: availability,
			Rating:       rating,
			URL:          e.Request.AbsoluteURL(href),
		})
		count++
	})

	c.OnError(func(r *colly.Response, err error) {
		logger.Error("Ошибка запроса категории", zap.String("url", url), zap.Error(err))
	})

	if err := c.Visit(url); err != nil {
		return nil, err
	}

	return books, nil
}

// RunParser — вся логика парсера: категории, книги, вывод результата.
// Теперь возвращает ошибку, чтобы вызывающий код мог её обработать.
func RunParser(cfg *Config, logger *zap.Logger) error {
	logger.Info("Конфигурация загружена",
		zap.String("base_url", cfg.Parser.BaseURL),
		zap.Int("max_books", cfg.Parser.MaxBooks),
		zap.Int("delay_sec", cfg.Parser.DelaySec),
	)

	categories, err := GetCategoryList(cfg, logger)
	if err != nil {
		return fmt.Errorf("получение категорий: %w", err)
	}
	if len(categories) == 0 {
		return fmt.Errorf("список категорий пуст — проверьте селектор и доступность сайта")
	}

	for _, cat := range categories {
		logger.Info("Парсинг категории", zap.String("category", cat.Name))

		books, err := GetBookList(cfg, cat.Href, cfg.Parser.MaxBooks, logger)
		if err != nil {
			// Проблема одной категории не роняет весь парсинг — логируем и идём дальше
			logger.Error("Ошибка при получении книг", zap.String("category", cat.Name), zap.Error(err))
			continue
		}

		for _, b := range books {
			fmt.Printf("Название: %s | Цена: %s | Наличие: %s | Рейтинг: %s | URL: %s\n",
				b.Title, b.Price, b.Availability, b.Rating, b.URL)
		}
	}

	logger.Info("Парсинг завершен")
	return nil
}

// ---------- CLI ----------

// Command описывает одну команду CLI
type Command struct {
	Name        string
	Description string
	Handler     func(args []string)
}

// CLI управляет набором команд
type CLI struct {
	commands map[string]*Command
	order    []string // Порядок команд для справки
	cfg      *Config  // Загруженный конфиг — доступен всем командам
	logger   *zap.Logger
}

// NewCLI создает экземпляр CLI и регистрирует встроенные команды
func NewCLI(logger *zap.Logger, cfg *Config) *CLI {
	cli := &CLI{
		commands: make(map[string]*Command),
		cfg:      cfg,
		logger:   logger,
	}

	// Команда "run" для запуска парсера
	cli.RegisterCommand("run", "Запуск парсера", func(args []string) {
		if err := cmd.RunParser(args); err != nil {
			fmt.Printf("Ошибка при запуске парсера: %v\n", err)
		}
	})

	// Команда "config" — показать текущие параметры
	cli.RegisterCommand("config", "Показать параметры конфигурации", func(args []string) {
		fmt.Printf("Database URL: %s\n", cli.cfg.Database.URL)
		fmt.Printf("Worker Type: %d\n", cli.cfg.Worker.Type)
		fmt.Printf("Max Recipes: %d\n", cli.cfg.Worker.MaxRecipes)
		fmt.Printf("Timeout: %d\n", cli.cfg.Worker.Timeout)
		fmt.Printf("Max Retries: %d\n", cli.cfg.Worker.MaxRetries)
		fmt.Printf("Retry Interval: %d\n", cli.cfg.Worker.RetryInterval)
	})

	// Команда "help" — показывает список команд
	cli.RegisterCommand("help", "Вывод справки по командам", func(args []string) {
		cli.PrintHelp()
	})

	// Команда "exit" для выхода
	cli.RegisterCommand("exit", "Выход из программы", func(args []string) {
		fmt.Println("Завершение работы.")
		os.Exit(0)
	})

	return cli
}

// RegisterCommand добавляет новую команду
func (c *CLI) RegisterCommand(name, description string, handler func(args []string)) {
	c.commands[name] = &Command{Name: name, Description: description, Handler: handler}
	c.order = append(c.order, name)
}

// PrintHelp выводит список доступных команд
func (c *CLI) PrintHelp() {
	fmt.Println("Доступные команды:")
	for _, name := range c.order {
		fmt.Printf(" %-8s — %s\n", c.commands[name].Name, c.commands[name].Description)
	}
	fmt.Println("\nПример: run -config=config/config.yaml")
}

// Run запускает интерактивный цикл: читает команды из stdin
func (c *CLI) Run() {
	// 1. Проверяем, переданы ли аргументы при запуске из терминала (os.Args)
	if len(os.Args) > 1 {
		name := os.Args[1]
		args := os.Args[2:]

		cmd, ok := c.commands[name]
		if !ok {
			fmt.Printf("Неизвестная команда: %s (help — список команд)\n", name)
			return
		}
		cmd.Handler(args)
		return
	}

	// 2. Если аргументов нет — запускаем интерактивный режим
	fmt.Println("Введите команду (help — список команд):")
	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("> ")
		if !scanner.Scan() {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		name, args := parts[0], parts[1:]

		cmd, ok := c.commands[name]
		if !ok {
			fmt.Printf("Неизвестная команда: %s (help — список команд)\n", name)
			continue
		}
		cmd.Handler(args)
	}
}

// ---------- Точка входа ----------

func main() {
	go func() {
		log.Println("Starting pprof server on :6060")
		log.Println(http.ListenAndServe("localhost:6060", nil))
	}()

	// Загрузка конфигурации
	cfg, err := LoadConfig("config/config.yaml")
	if err != nil {
		log.Fatalf("Ошибка загрузки конфигурации: %v", err)
	}

	// Логгер zap
	logger, _ := zap.NewDevelopment()
	defer logger.Sync()

	// Вывод параметров воркера и БД при старте
	fmt.Printf("Database URL: %s\n", cfg.Database.URL)
	fmt.Printf("Worker Type: %d\n", cfg.Worker.Type)
	fmt.Printf("Max Recipes: %d\n", cfg.Worker.MaxRecipes)
	fmt.Printf("Timeout: %d\n", cfg.Worker.Timeout)
	fmt.Printf("Max Retries: %d\n", cfg.Worker.MaxRetries)
	fmt.Printf("Retry Interval: %d\n", cfg.Worker.RetryInterval)

	cli := NewCLI(logger, cfg)
	cli.Run()
}
