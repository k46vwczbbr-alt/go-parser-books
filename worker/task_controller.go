package worker

import (
	"context"
	"sync"
	"time"

	"github.com/k46vwczbbr-alt/go-parser-books/database"
	"github.com/k46vwczbbr-alt/go-parser-books/stats"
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

	workersWg sync.WaitGroup // горутины воркеров
	resultsWg sync.WaitGroup // горутина ProcessResults
	pending   sync.WaitGroup // отправленные, но ещё не сохранённые задачи

	done chan struct{} // закрывается в Stop(): сигнал, что новых задач не будет

	DBService *database.DBService

	stopped bool
	st      *stats.ParserStats
}

// NewTaskController создает новый экземпляр TaskController
// NewTaskController создает новый экземпляр TaskController
func NewTaskController(cw *CategoryWorker, concurrency int, logger *zap.Logger, retryInterval time.Duration, maxRetries int, db *database.DBService, st *stats.ParserStats) *TaskController {
	return &TaskController{
		CategoryWorker: cw,
		RecipeWorkers:  make([]*RecipeWorker, 0, concurrency),

		// Инициализация каналов с ограничением на количество задач
		TaskQueue:   make(chan Task, 100),
		ResultQueue: make(chan Result, 100),

		WorkersCount:  concurrency,
		Logger:        logger,
		retryInterval: retryInterval,
		maxRetries:    maxRetries,
		DBService:     db,
		done:          make(chan struct{}),
		st:            st,
	}
}

// WaitForRecipes ожидает достижения целевого количества обработанных рецептов
func (tc *TaskController) WaitForRecipes(worker *RecipeWorker, targetCount int) {
	worker.WaitForProcessedCount(targetCount)
	tc.Logger.Info("Достигнуто целевое количество обработанных рецептов",
		zap.Int("target", targetCount),
		zap.Int("count", worker.GetProcessedCount()))
}

// InitWorkerPool инициализирует пул воркеров
func (tc *TaskController) InitWorkerPool(maxRecipes int, rps int, timeout time.Duration) {
	if tc.WorkersCount <= 0 {
		tc.WorkersCount = 1
	}
	for i := 0; i < tc.WorkersCount; i++ {
		worker := NewRecipeWorker(tc.Logger, maxRecipes, rps, timeout, tc.st)
		tc.RecipeWorkers = append(tc.RecipeWorkers, worker)

		tc.workersWg.Add(1)
		go func() {
			defer tc.workersWg.Done()
			worker.ProcessTasks(tc.TaskQueue, tc.ResultQueue)
		}()
	}

	tc.Logger.Info("Worker pool initialized", zap.Int("workers_count", tc.WorkersCount))
}

// Start запускает контроллер задач для обработки всех задач из очереди
func (tc *TaskController) Start(maxRecipes int, rps int, timeout time.Duration) {
	tc.InitWorkerPool(maxRecipes, rps, timeout)

	tc.resultsWg.Add(1)
	go func() {
		defer tc.resultsWg.Done()
		tc.ProcessResults()
	}()
}

// Done возвращает канал завершения: закрывается после Stop()
func (tc *TaskController) Done() <-chan struct{} {
	return tc.done
}

// Submit отправляет задачу в очередь. Возвращает false, если контроллер остановлен.
func (tc *TaskController) Submit(task Task) bool {
	select {
	case <-tc.done:
		return false
	default:
	}
	select {
	case <-tc.done:
		return false
	case tc.TaskQueue <- task:
		tc.pending.Add(1)
		return true
	}
}

// Stop сигнализирует об остановке (например, по Ctrl+C).
// Каналы закрывает тот, кто их наполняет, после чего вызывает Finish().
func (tc *TaskController) Stop() {
	if tc.stopped {
		return
	}
	tc.stopped = true
	close(tc.done)
}

// Finish дожидается полного завершения работы.
// Вызывается ПОСЛЕ close(TaskQueue) тем, кто наполнял очередь.
func (tc *TaskController) Finish() {
	tc.pending.Wait()   // все отправленные задачи дали сохранённый результат
	tc.workersWg.Wait() // воркеры вышли (TaskQueue уже закрыт)
	close(tc.ResultQueue)
	tc.resultsWg.Wait() // ProcessResults дочитал буфер и сохранил всё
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

		// Задача полностью обработана и результат сохранён — снимаем счётчик
		tc.pending.Done()
	}
}
