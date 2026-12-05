package cmd

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/k46vwczbbr-alt/go-parser-books/config"
	"github.com/k46vwczbbr-alt/go-parser-books/database"
	"github.com/k46vwczbbr-alt/go-parser-books/entity"
	"github.com/k46vwczbbr-alt/go-parser-books/pkg/cache"
	"github.com/k46vwczbbr-alt/go-parser-books/pkg/metrics"
	"github.com/k46vwczbbr-alt/go-parser-books/stats"
	"github.com/k46vwczbbr-alt/go-parser-books/worker"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"go.uber.org/zap"
)

// startMetricsServer запускает HTTP-сервер с эндпоинтом /metrics для Prometheus
func startMetricsServer() {
	http.Handle("/metrics", promhttp.Handler())
	if err := http.ListenAndServe(":2112", nil); err != nil {
		log.Printf("Metrics server stopped: %v", err)
	}
}

// RunParser запускает контроллер задач и управляет процессом парсинга
func RunParser(args []string) error {
	// Инициализация логгера zap
	logger, err := zap.NewProduction()
	if err != nil {
		log.Fatalf("Не удалось инициализировать логгер: %v", err)
	}
	defer logger.Sync()

	// Инициализация метрик
	metrics.Init()

	// Сбор статистики парсинга
	st := stats.NewParserStats()

	// Запуск HTTP-сервера для экспорта метрик
	go startMetricsServer()

	// Загрузка конфигурации
	cfg, err := config.LoadConfig("config/config.yaml")
	if err != nil {
		logger.Fatal("Ошибка загрузки конфигурации", zap.Error(err))
	}

	// Инициализация базы данных
	dbService, err := database.NewDBService(cfg.Database.URL)
	if err != nil {
		logger.Fatal("Ошибка подключения к базе данных", zap.Error(err))
	}
	defer dbService.Close()

	ctx := context.Background()

	// Создание таблиц, если их ещё нет
	if err := dbService.CreateTables(ctx); err != nil {
		logger.Fatal("Ошибка создания таблиц", zap.Error(err))
	}

	// Считывание параметров из конфигурации
	timeout := cfg.Worker.Timeout
	maxRecipes := cfg.Worker.MaxRecipes
	retryInterval := cfg.Worker.RetryInterval
	maxRetries := cfg.Worker.MaxRetries
	concurrency := cfg.Worker.Concurrency
	rps := cfg.Worker.RPS

	// Создание кеша
	memoryCache := cache.NewMemoryCache()

	// Создание воркера для категорий с передачей лимитера и кеша
	categoryWorker := worker.NewCategoryWorker(logger, float64(rps), time.Duration(timeout)*time.Second, memoryCache, st)

	// Создание контроллера задач с DI для работы с базой данных
	taskController := worker.NewTaskController(categoryWorker, concurrency, logger, time.Duration(retryInterval)*time.Second, maxRetries, dbService, st)

	// Запуск контроллера задач и пула воркеров
	go taskController.Start(maxRecipes, rps, time.Duration(timeout)*time.Second)

	// Логирование запуска задачи
	logger.Info("Adding category parsing task to the queue")

	// Парсинг категорий
	// Создаем канал для категорий
	categoryQueue := make(chan entity.Category)

	// Запускаем парсинг категорий в отдельной горутине и передаем категории в канал
	go func() {
		err := categoryWorker.Start(categoryQueue) // Передаем канал в Start
		if err != nil {
			logger.Fatal("Ошибка парсинга категорий", zap.Error(err))
		}
	}()

	// Канал завершения: закрывается, когда весь парсинг закончился
	finished := make(chan struct{})

	// Обрабатываем категории: отправляем их на сохранение и добавляем задачи на парсинг рецептов.
	// Эта горутина — единственный отправитель в TaskQueue,
	// поэтому именно она закрывает канал (это безопасно).
	go func() {
		defer func() {
			close(taskController.TaskQueue) // воркеры выходят из range
			taskController.Finish()         // дожидаемся сохранения всех результатов

			close(dbService.CategorySaveChan)
			close(dbService.RecipeSaveChan)

			logger.Info("Парсинг завершен.")
			close(finished)
		}()

		for category := range categoryQueue {
			// Остановка по Ctrl+C: перестаём наполнять очередь
			select {
			case <-taskController.Done():
				return
			default:
			}

			// Отправляем категорию на асинхронное сохранение
			dbService.CategorySaveChan <- []entity.Category{category}

			// Добавляем задачу на парсинг рецептов
			logger.Info("Adding recipe parsing task for category", zap.String("category_name", category.Name))
			taskController.Submit(worker.Task{
				ID:       category.Name,
				Type:     "recipe",
				Category: &category,
			})
		}
	}()

	// Ctrl+C только сигналит — всю последовательность завершения
	// выполняет горутина с категориями
	stopChan := make(chan os.Signal, 1)
	signal.Notify(stopChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-stopChan
		logger.Info("Получен сигнал остановки, завершаю работу")
		taskController.Stop()
	}()

	// Ждём естественного (или сигнального) завершения
	<-finished

	// Итоговая сводка: после close(finished) вся статистика уже собрана
	logger.Info("Parser finished", zap.String("summary", st.Summary()))
	return nil
}
