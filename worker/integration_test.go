package worker

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/k46vwczbbr-alt/go-parser-books/pkg/cache"
	"go.uber.org/zap"
)

// TestWorkerIntegration проверяет полный цикл: парсинг категорий → задачи → парсинг рецептов
func TestWorkerIntegration(t *testing.T) {
	logger := zap.NewNop() // no-op логгер для тестов
	memCache := cache.NewMemoryCache()

	taskQueue := make(chan Task, 10)
	resultQueue := make(chan Result, 10)
	errChan := make(chan error, 1) // канал для передачи ошибок из горутин

	categoryWorker := NewCategoryWorker(logger, 5, time.Second*10, memCache)
	recipeWorker := NewRecipeWorker(logger, 10, 5, time.Second*10)

	var wg sync.WaitGroup

	// Горутина-поставщик: парсинг категорий и отправка задач в очередь
	wg.Add(1)
	go func() {
		defer wg.Done()

		categories, err := categoryWorker.Start()
		if err != nil {
			errChan <- err
			close(taskQueue)
			return
		}
		if len(categories) == 0 {
			errChan <- fmt.Errorf("expected at least one category, got %d", len(categories))
			close(taskQueue)
			return
		}

		for _, category := range categories {
			taskQueue <- Task{
				ID:       category.Name,
				Type:     "recipe",
				Category: &category,
			}
		}
		close(taskQueue) // закрываем TaskQueue, когда все задачи отправлены
	}()

	// Горутина-обработчик: воркер рецептов разбирает очередь
	wg.Add(1)
	go func() {
		defer wg.Done()
		recipeWorker.ProcessTasks(taskQueue, resultQueue)
	}()

	// Сборщик результатов: читает resultQueue, пока он не будет закрыт
	var mu sync.Mutex
	var results []Result
	resultsDone := make(chan struct{})
	go func() {
		for result := range resultQueue {
			mu.Lock()
			results = append(results, result)
			mu.Unlock()
		}
		close(resultsDone)
	}()

	// Ждём завершения горутин и только потом закрываем resultQueue
	wg.Wait()
	close(resultQueue)
	<-resultsDone

	// Проверяем ошибки из горутин
	select {
	case err := <-errChan:
		t.Fatalf("Test failed: %v", err)
	default:
	}

	// Проверки
	if len(results) == 0 {
		t.Fatalf("Expected at least one result, got %d", len(results))
	}
	for _, result := range results {
		if len(result.Recipes) == 0 {
			t.Errorf("Expected at least one recipe for task '%s', got 0", result.TaskID)
		}
	}
}
