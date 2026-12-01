package cmd

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
	"github.com/k46vwczbbr-alt/go-parser-books/config"
	"github.com/k46vwczbbr-alt/go-parser-books/worker"
	"go.uber.org/zap"
)

// parse запускает контроллер задач и управляет процессом парсинга.
func parse(parseType, maxRecipes, concurrency int) {
	logger, err := zap.NewProduction()
	if err != nil {
		log.Fatalf("Не удалось инициализировать логгер: %v", err)
	}
	defer logger.Sync()

	// Загрузка конфигурации (если файл отсутствует, используем значения по умолчанию)
	timeout := 30
	if cfg, err := config.LoadConfig("config/config.yaml"); err == nil {
		if cfg.Worker.Timeout > 0 {
			timeout = cfg.Worker.Timeout
		}
		if maxRecipes == 0 && cfg.Worker.MaxRecipes > 0 {
			maxRecipes = int(cfg.Worker.MaxRecipes)
		}
	}

	// Создание воркеров
	categoryWorker := worker.NewCategoryWorker(logger, time.Duration(timeout)*time.Second)
	recipeWorker := worker.NewRecipeWorker(logger, maxRecipes, time.Duration(timeout)*time.Second)

	// Создание и запуск контроллера задач
	taskController := worker.NewTaskController(categoryWorker, recipeWorker, logger)
	go taskController.Start()

	switch parseType {
	case 1, 2:
		logger.Info("Отправка задачи парсинга категорий в очередь...", zap.Int("parseType", parseType))
		taskController.TaskQueue <- worker.Task{Type: "category"}
	default:
		logger.Error("Неверный тип парсинга. Используйте 1 для полного парсинга или 2 для парсинга только категорий.")
		taskController.Stop()
		return
	}

	// Ожидание сигнала завершения (Ctrl+C)
	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, syscall.SIGINT, syscall.SIGTERM)
	<-stopChan

	taskController.Stop()
	logger.Info("Парсинг завершен.")
}

// RunParser запускает парсер с переданными аргументами.
func RunParser(args []string) error {
	var (
		parseType   int
		maxRecipes  int
		concurrency int
	)

	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fs.IntVar(&parseType, "type", 1, "Тип парсинга: 1 - полный, 2 - только категории")
	fs.IntVar(&maxRecipes, "recipes", 10, "Количество рецептов для каждой категории")
	fs.IntVar(&concurrency, "concurrency", 5, "Количество одновременных потоков")

	if err := fs.Parse(args); err != nil {
		return err
	}

	log.Println("Запуск парсера с параметрами:")
	log.Printf("Тип парсинга: %d\n", parseType)
	log.Printf("Количество рецептов: %d\n", maxRecipes)
	log.Printf("Количество одновременных потоков: %d\n", concurrency)

	parse(parseType, maxRecipes, concurrency)

	return nil
}
