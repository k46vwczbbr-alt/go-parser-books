package worker

import (
	"testing"
	"time"

	"go.uber.org/zap"
)

// TestRecipeWorkerProcessTasks проверяет обработку задачи и отправку результата
func TestRecipeWorkerProcessTasks(t *testing.T) {
	logger := zap.NewNop()
	recipeWorker := NewRecipeWorker(logger, 10, 5, time.Second*10)

	taskQueue := make(chan Task, 1)
	resultQueue := make(chan Result, 1)

	category := Category{
		Name: "travel",
		Href: "https://books.toscrape.com/catalogue/category/books/travel_2/index.html",
	}

	taskQueue <- Task{
		ID:       "travel",
		Type:     "recipe",
		Category: &category,
	}
	close(taskQueue)

	go recipeWorker.ProcessTasks(taskQueue, resultQueue)

	result := <-resultQueue

	if len(result.Recipes) == 0 {
		t.Errorf("Expected at least one recipe, got %d", len(result.Recipes))
	}

	if result.TaskID != "travel" {
		t.Errorf("Expected task ID 'travel', got %s", result.TaskID)
	}
}
