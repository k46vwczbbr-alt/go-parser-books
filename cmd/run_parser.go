package cmd

import (
	"fmt"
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
// RunParser запускает контроллер задач и управляет процессом парсинга
func RunParser(args []string) error {
	// Инициализация логгера zap (для отладки удобнее zap.NewDevelopment())
	logger, err := zap.NewProduction()
	if err != nil {
		return fmt.Errorf("не удалось инициализировать логгер: %w", err)
	}
	defer logger.Sync()

	// Загрузка конфигурации
	cfg, err := config.LoadConfig("config/config.yaml")
	if err != nil {
		return fmt.Errorf("ошибка загрузки конфигурации: %w", err)
	}

	// Считывание параметров из конфигурации
	timeout := cfg.Worker.Timeout
	maxRecipes := cfg.Worker.MaxRecipes

	// Создание воркеров с использованием конфигурации
	categoryWorker := worker.NewCategoryWorker(logger, time.Duration(timeout)*time.Second)
	recipeWorker := worker.NewRecipeWorker(logger, int(maxRecipes), time.Duration(timeout)*time.Second)

	// Создание контроллера задач
	taskController := worker.NewTaskController(categoryWorker, recipeWorker, logger)

	// Запуск контроллера задач в отдельной горутине
	go taskController.Start()

	// Добавление задачи для парсинга категорий
	logger.Info("Adding category parsing task to the queue")
	taskController.TaskQueue <- worker.Task{Type: "category"}

	// Обработка сигналов для корректной остановки воркеров
	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, syscall.SIGINT, syscall.SIGTERM)

	// Ожидание сигнала остановки (Ctrl+C или SIGTERM)
	<-stopChan

	// Остановка контроллера задач
	taskController.Stop()
	logger.Info("Парсинг завершен.")

	return nil
}
