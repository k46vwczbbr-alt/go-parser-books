package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/k46vwczbbr-alt/go-parser-books/config"
	"github.com/k46vwczbbr-alt/go-parser-books/worker"
	"go.uber.org/zap"
)

// RunParser запускает контроллер задач и управляет процессом парсинга
func RunParser(args []string) error {

	// Инициализация логгера zap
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
	retryInterval := cfg.Worker.RetryInterval
	maxRetries := cfg.Worker.MaxRetries

	// Создание воркеров с использованием конфигурации
	categoryWorker := worker.NewCategoryWorker(logger, time.Duration(timeout)*time.Second)
	recipeWorker := worker.NewRecipeWorker(logger, int(maxRecipes), time.Duration(timeout)*time.Second)

	// Создание контроллера задач
	taskController := worker.NewTaskController(categoryWorker, recipeWorker, logger, time.Duration(retryInterval)*time.Second, int(maxRetries))

	// Запуск контроллера задач и воркеров
	go taskController.Start()

	// Логирование запуска задачи
	logger.Info("Adding category parsing task to the queue")

	// Добавление задачи для парсинга категорий
	taskController.TaskQueue <- worker.Task{Type: "category"}

	// Обработка сигналов для корректной остановки воркеров
	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, syscall.SIGINT, syscall.SIGTERM)

	// Ожидание сигнала остановки
	<-stopChan

	// Остановка контроллера задач
	taskController.Stop()
	logger.Info("Парсинг завершен.")
	return nil
}
