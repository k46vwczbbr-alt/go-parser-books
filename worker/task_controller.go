package worker

import (
	"context"
	"sync"
	"time"

	"github.com/k46vwczbbr-alt/go-parser-books/database"
	"go.uber.org/zap"
)

// Status определяет состояние задачи или воркера
type Status string

const (
	StatusIdle       Status = "Idle"
	StatusBusy       Status = "Busy"
	StatusError      Status = "Error"
	StatusPending    Status = "Pending"
	StatusInProgress Status = "In Progress"
	StatusCompleted  Status = "Completed"
)

// Task представляет собой задачу, которая должна быть обработана воркером
type Task struct {
	ID         string
	Type       string
	Category   *Category
	RetryCount int
}

// Result представляет результат выполнения задачи
type Result struct {
	TaskID  string
	Recipes []Recipe
}

// TaskController управляет распределением задач между воркерами
type TaskController struct {
	CategoryWorker *CategoryWorker
	RecipeWorkers  []*RecipeWorker // Пул воркеров для обработки рецептов

	TaskQueue   chan Task
	ResultQueue chan Result

	WorkersCount int // Количество воркеров
	Logger       *zap.Logger

	retryInterval time.Duration
	maxRetries    int

	wg        sync.WaitGroup
	DBService *database.DBService // DI для работы с базой данных

	stopped bool
}

// NewTaskController создает новый экземпляр TaskController
func NewTaskController(categoryWorker *CategoryWorker, workersCount int, logger *zap.Logger, retryInterval time.Duration, maxRetries int, dbService *database.DBService) *TaskController {

	return &TaskController{
		CategoryWorker: categoryWorker,
		RecipeWorkers:  make([]*RecipeWorker, 0, workersCount), // Создаем слайс для пула воркеров

		// Инициализация каналов с ограничением на количество задач
		TaskQueue:   make(chan Task, 100),   // Лимит на 100 задач в очереди
		ResultQueue: make(chan Result, 100), // Лимит на 100 результатов в очереди

		WorkersCount:  workersCount,
		Logger:        logger,
		retryInterval: retryInterval,
		maxRetries:    maxRetries,
		DBService:     dbService,
	}
}

// InitWorkerPool инициализирует пул воркеров
func (tc *TaskController) InitWorkerPool(maxRecipes int, rps int, timeout time.Duration) {
	if tc.WorkersCount <= 0 {
		tc.WorkersCount = 1
	}
	for i := 0; i < tc.WorkersCount; i++ {
		worker := NewRecipeWorker(tc.Logger, maxRecipes, rps, timeout)
		tc.RecipeWorkers = append(tc.RecipeWorkers, worker)

		tc.wg.Add(1)
		go func() {
			defer tc.wg.Done()
			worker.ProcessTasks(tc.TaskQueue, tc.ResultQueue)
		}()
	}

	tc.Logger.Info("Worker pool initialized", zap.Int("workers_count", tc.WorkersCount))
}

// Start запускает контроллер задач для обработки всех задач из очереди
func (tc *TaskController) Start(maxRecipes int, rps int, timeout time.Duration) {
	tc.InitWorkerPool(maxRecipes, rps, timeout)

	tc.wg.Add(1)
	go func() {
		defer tc.wg.Done()
		tc.ProcessResults()
	}()
}

// Stop завершает работу контроллера задач
func (tc *TaskController) Stop() {
	if tc.stopped {
		return // защита от повторного вызова
	}
	tc.stopped = true

	// Закрываем каналы: воркеры завершат циклы после опустошения очередей
	close(tc.TaskQueue)
	close(tc.ResultQueue)

	// Ждём, пока все горутины закончат работу. Done() здесь не нужен —
	// его вызывают сами горутины через defer
	tc.wg.Wait()
}

// ProcessResults обрабатывает результаты из канала ResultQueue и сохраняет их в базу данных
func (tc *TaskController) ProcessResults() {
	ctx := context.Background()
	for result := range tc.ResultQueue {
		// Логирование результата
		tc.Logger.Info("Result received", zap.String("task_id", result.TaskID), zap.Int("recipes_count", len(result.Recipes)))

		// Сохранение рецептов в базу данных
		if err := tc.DBService.SaveRecipes(ctx, result.Recipes); err != nil {
			tc.Logger.Error("Failed to save recipes", zap.Error(err))
		} else {
			tc.Logger.Info("Recipes saved successfully", zap.String("task_id", result.TaskID))
		}
	}
}
